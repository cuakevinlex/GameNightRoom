package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"gamenightroom/internal/game"
)

func newTestServer(t *testing.T, origins ...string) *httptest.Server {
	t.Helper()
	frontend := fstest.MapFS{
		"index.html":       {Data: []byte("<h1>index</h1>")},
		"host.html":        {Data: []byte("<h1>host</h1>")},
		"play.html":        {Data: []byte("<h1>play</h1>")},
		"scoreboard.html":  {Data: []byte("<h1>scoreboard</h1>")},
		"common.js":        {Data: []byte("// js")},
		"sounds/steal.mp3": {Data: []byte("ID3")},
	}
	srv := httptest.NewServer(New(Options{
		Store:          game.NewStore(time.Hour),
		Frontend:       frontend,
		AllowedOrigins: origins,
	}))
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, srv *httptest.Server, path string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	res, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// room creates a room, joins the named players and starts the game;
// returns code, host token, player tokens.
func room(t *testing.T, srv *httptest.Server, names ...string) (string, string, []string) {
	t.Helper()
	_, r := post(t, srv, "/api/create", nil)
	code, ht := r["code"].(string), r["hostToken"].(string)
	var tokens []string
	for _, n := range names {
		status, j := post(t, srv, "/api/join", map[string]any{"code": code, "name": n})
		if status != 200 {
			t.Fatalf("join %s: %d %v", n, status, j)
		}
		tokens = append(tokens, j["playerToken"].(string))
	}
	if len(names) > 0 {
		body := map[string]any{"code": code, "token": ht, "action": "startGame"}
		if status, j := post(t, srv, "/api/host", body); status != 200 {
			t.Fatalf("startGame: %d %v", status, j)
		}
	}
	return code, ht, tokens
}

func TestAPIStatusCodes(t *testing.T) {
	srv := newTestServer(t)
	code, ht, tokens := room(t, srv, "Alice")

	cases := []struct {
		name   string
		path   string
		body   any
		status int
	}{
		{"unknown room", "/api/join", map[string]any{"code": "ZZZZ", "name": "x"}, 404},
		{"lowercase code works", "/api/join", map[string]any{"code": strings.ToLower(code), "name": "Bob"}, 200},
		{"duplicate name", "/api/join", map[string]any{"code": code, "name": "alice"}, 400},
		{"bad host token", "/api/host", map[string]any{"code": code, "token": "nope", "action": "resetScores"}, 403},
		{"good host action", "/api/host", map[string]any{"code": code, "token": ht, "action": "resetScores"}, 200},
		{"unknown action", "/api/host", map[string]any{"code": code, "token": ht, "action": "explode"}, 400},
		{"bad player token", "/api/player", map[string]any{"code": code, "token": "nope", "action": "buzz"}, 403},
		{"buzz", "/api/player", map[string]any{"code": code, "token": tokens[0], "action": "buzz"}, 200},
		{"wrong type for code", "/api/join", map[string]any{"code": 42, "name": "x"}, 404},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if status, body := post(t, srv, c.path, c.body); status != c.status {
				t.Errorf("status = %d (%v), want %d", status, body, c.status)
			}
		})
	}
}

func TestBadBodies(t *testing.T) {
	srv := newTestServer(t)
	res, _ := http.Post(srv.URL+"/api/join", "application/json", strings.NewReader("{not json"))
	if res.StatusCode != 400 {
		t.Errorf("invalid JSON: %d", res.StatusCode)
	}
	big := `{"name":"` + strings.Repeat("x", maxBodyBytes) + `"}`
	res, _ = http.Post(srv.URL+"/api/join", "application/json", strings.NewReader(big))
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("huge body: %d", res.StatusCode)
	}
	res, _ = http.Get(srv.URL + "/api/create")
	if res.StatusCode == 200 {
		t.Error("GET /api/create should not create a room")
	}
}

func TestEndRoomDeletesIt(t *testing.T) {
	srv := newTestServer(t)
	code, ht, _ := room(t, srv)
	if s, _ := post(t, srv, "/api/host", map[string]any{"code": code, "token": ht, "action": "endRoom"}); s != 200 {
		t.Fatal("endRoom failed")
	}
	if s, _ := post(t, srv, "/api/join", map[string]any{"code": code, "name": "late"}); s != 404 {
		t.Fatalf("joining an ended room: %d", s)
	}
}

// sse reads Server-Sent Events from a live stream.
type sse struct {
	res *http.Response
	sc  *bufio.Scanner
}

func openEvents(t *testing.T, srv *httptest.Server, query string) *sse {
	t.Helper()
	res, err := http.Get(srv.URL + "/api/events?" + query)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	return &sse{res, bufio.NewScanner(res.Body)}
}

// next returns the next data message (skipping pings), failing after 3s.
func (s *sse) next(t *testing.T) map[string]any {
	t.Helper()
	got := make(chan map[string]any, 1)
	go func() {
		event := ""
		for s.sc.Scan() {
			line := s.sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && event != "ping":
				var m map[string]any
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m)
				got <- m
				return
			case line == "":
				event = ""
			}
		}
		close(got)
	}()
	select {
	case m, ok := <-got:
		if !ok {
			t.Fatal("stream closed")
		}
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("no event within 3s")
	}
	return nil
}

func TestEventStream(t *testing.T) {
	srv := newTestServer(t)
	code, ht, tokens := room(t, srv, "Alice", "Bob")

	host := openEvents(t, srv, "code="+code+"&role=host&token="+ht)
	if first := host.next(t); first["code"] != code {
		t.Fatalf("first host event = %v", first)
	}
	alice := openEvents(t, srv, "code="+code+"&role=player&token="+tokens[0])
	if me := alice.next(t)["me"].(map[string]any); me["name"] != "Alice" {
		t.Fatalf("alice sees me = %v", me)
	}
	// Alice connecting shows her as online to the host.
	online := host.next(t)["players"].([]any)[0].(map[string]any)["online"]
	if online != true {
		t.Fatalf("alice online = %v", online)
	}

	post(t, srv, "/api/player", map[string]any{"code": code, "token": tokens[1], "action": "buzz"})
	b := alice.next(t)["buzzer"].(map[string]any)
	if q := b["queue"].([]any); len(q) != 1 || q[0].(map[string]any)["name"] != "Bob" {
		t.Fatalf("alice didn't see bob's buzz: %v", b)
	}

	// kicked players are told and the stream ends
	var bobID string
	for _, p := range host.next(t)["players"].([]any) {
		if p.(map[string]any)["name"] == "Bob" {
			bobID = p.(map[string]any)["id"].(string)
		}
	}
	bob := openEvents(t, srv, "code="+code+"&role=player&token="+tokens[1])
	bob.next(t)
	post(t, srv, "/api/host", map[string]any{"code": code, "token": ht, "action": "kick", "playerId": bobID})
	if end := bob.next(t); end["ended"] != true || end["reason"] != "kicked" {
		t.Fatalf("bob after kick = %v", end)
	}
}

func TestEventStreamRejections(t *testing.T) {
	srv := newTestServer(t)
	code, _, _ := room(t, srv)
	if m := openEvents(t, srv, "code=NOPE&role=display").next(t); m["reason"] != "notfound" {
		t.Errorf("unknown room = %v", m)
	}
	if m := openEvents(t, srv, "code="+code+"&role=host&token=bad").next(t); m["error"] != "unauthorized" {
		t.Errorf("bad host token = %v", m)
	}
	if m := openEvents(t, srv, "code="+code+"&role=player&token=bad").next(t); m["error"] != "unauthorized" {
		t.Errorf("bad player token = %v", m)
	}
	if m := openEvents(t, srv, "code="+code+"&role=display").next(t); m["code"] != code {
		t.Errorf("display = %v", m)
	}
}

// A phone that vanished without closing its connection stops answering pings, and
// the host then sees it as disconnected.
func TestSilentPhonesAreDropped(t *testing.T) {
	srv := httptest.NewServer(New(Options{Store: game.NewStore(time.Hour), PingEvery: 100 * time.Millisecond}))
	t.Cleanup(srv.Close)
	code, ht, tokens := room(t, srv, "Gone", "There", "Old page")

	openEvents(t, srv, "code="+code+"&role=player&pong=1&token="+tokens[0]) // never answers
	there := openEvents(t, srv, "code="+code+"&role=player&pong=1&token="+tokens[1])
	openEvents(t, srv, "code="+code+"&role=player&token="+tokens[2]) // doesn't know about answering
	go func() {
		for there.sc.Scan() {
			if there.sc.Text() == "event: ping" {
				b, _ := json.Marshal(map[string]any{"code": code, "token": tokens[1], "action": "pong"})
				if res, err := http.Post(srv.URL+"/api/player", "application/json", bytes.NewReader(b)); err == nil {
					res.Body.Close()
				}
			}
		}
	}()

	online := func() map[string]bool {
		out := map[string]bool{}
		for _, p := range openEvents(t, srv, "code="+code+"&role=host&token="+ht).next(t)["players"].([]any) {
			p := p.(map[string]any)
			out[p["name"].(string)] = p["online"].(bool)
		}
		return out
	}
	if got := online(); !got["Gone"] || !got["There"] || !got["Old page"] {
		t.Fatalf("everyone should start connected: %v", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for online()["Gone"] {
		if time.Now().After(deadline) {
			t.Fatal("the silent phone still counts as connected")
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	if got := online(); !got["There"] || !got["Old page"] {
		t.Fatalf("dropped a phone that's still there: %v", got)
	}
}

// A buzz counts from when the whole request is in, so opening one early and
// finishing it later doesn't jump the queue.
func TestHalfSentBuzzGainsNothing(t *testing.T) {
	srv := newTestServer(t)
	code, ht, tokens := room(t, srv, "Sly", "Fair")
	body := fmt.Sprintf(`{"code":%q,"token":%q,"action":"buzz"}`, code, tokens[0])
	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /api/player HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n%s", len(body), body[:10])
	time.Sleep(50 * time.Millisecond)
	post(t, srv, "/api/player", map[string]any{"code": code, "token": tokens[1], "action": "buzz"})
	fmt.Fprint(conn, body[10:])
	if res, err := http.ReadResponse(bufio.NewReader(conn), nil); err != nil || res.StatusCode != 200 {
		t.Fatalf("Sly's buzz: %v %v", res, err)
	}
	q := openEvents(t, srv, "code="+code+"&role=host&token="+ht).next(t)["buzzer"].(map[string]any)["queue"].([]any)
	if len(q) != 2 || q[0].(map[string]any)["name"] != "Fair" {
		t.Fatalf("queue = %v", q)
	}
}

func TestFullServerAnswers503(t *testing.T) {
	rec := httptest.NewRecorder()
	writeErr(rec, &game.Error{Msg: "full", Kind: game.KindUnavailable})
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

func TestCORS(t *testing.T) {
	srv := newTestServer(t, "https://pages.example", " https://other.example/ ")
	preflight := func(origin string) *http.Response {
		req, _ := http.NewRequest(http.MethodOptions, srv.URL+"/api/create", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	for _, o := range []string{"https://pages.example", "https://other.example"} {
		res := preflight(o)
		if res.StatusCode != 204 || res.Header.Get("Access-Control-Allow-Origin") != o {
			t.Errorf("allowed origin %s: %d %q", o, res.StatusCode, res.Header.Get("Access-Control-Allow-Origin"))
		}
	}
	if res := preflight("https://evil.example"); res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Error("unlisted origin was allowed")
	}

	open := newTestServer(t, "*")
	req, _ := http.NewRequest(http.MethodPost, open.URL+"/api/create", nil)
	req.Header.Set("Origin", "https://anything.example")
	res, _ := http.DefaultClient.Do(req)
	if res.Header.Get("Access-Control-Allow-Origin") != "https://anything.example" {
		t.Error("* should allow any origin")
	}

	closed := newTestServer(t) // no origins: same-origin only
	req, _ = http.NewRequest(http.MethodPost, closed.URL+"/api/create", nil)
	req.Header.Set("Origin", "https://pages.example")
	res, _ = http.DefaultClient.Do(req)
	if res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Error("CORS headers sent with no allowed origins")
	}
}

func TestStaticFiles(t *testing.T) {
	srv := newTestServer(t)
	get := func(path string) (int, string) {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	for path, want := range map[string]string{"/": "index", "/host": "host", "/play": "play", "/join": "play", "/common.js": "// js"} {
		if status, body := get(path); status != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d %q", path, status, body)
		}
	}
	if status, _ := get("/sounds/steal.mp3"); status != 200 {
		t.Errorf("sound file: %d", status)
	}
	for _, path := range []string{"/sounds/", "/missing.js", "/../server.go", "/%2e%2e/server.go"} {
		if status, _ := get(path); status != 404 {
			t.Errorf("%s: %d, want 404", path, status)
		}
	}
	if status, _ := get("/healthz"); status != 200 {
		t.Error("healthz")
	}
}

func TestAPIOnlyServesNoPages(t *testing.T) {
	srv := httptest.NewServer(New(Options{Store: game.NewStore(time.Hour)}))
	defer srv.Close()
	res, _ := http.Get(srv.URL + "/host")
	if res.StatusCode != 404 {
		t.Errorf("api-only /host: %d", res.StatusCode)
	}
}

func TestInfoReportsLANURL(t *testing.T) {
	srv := httptest.NewServer(New(Options{Store: game.NewStore(time.Hour), LANURL: "http://192.168.1.20:8000"}))
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/info")
	if err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	_ = json.NewDecoder(res.Body).Decode(&info)
	if info["lanUrl"] != "http://192.168.1.20:8000" {
		t.Fatalf("info = %v", info)
	}
}

func TestCreateScoreboard(t *testing.T) {
	srv := newTestServer(t)
	_, r := post(t, srv, "/api/create", map[string]any{"kind": "scoreboard"})
	code, ht := r["code"].(string), r["hostToken"].(string)
	if status, _ := post(t, srv, "/api/join", map[string]any{"code": code, "name": "Phone"}); status != 400 {
		t.Errorf("join a scoreboard: status %d, want 400", status)
	}
	body := map[string]any{"code": code, "token": ht, "action": "addTeam", "name": "Team A"}
	if status, j := post(t, srv, "/api/host", body); status != 200 {
		t.Errorf("addTeam: %d %v", status, j)
	}
	res, err := http.Get(srv.URL + "/scoreboard")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Errorf("GET /scoreboard: %d", res.StatusCode)
	}
}

// scoreboard creates a scoreboard room; returns code and host token.
func scoreboard(t *testing.T, srv *httptest.Server) (string, string) {
	t.Helper()
	status, r := post(t, srv, "/api/create", map[string]any{"kind": "scoreboard"})
	if status != 200 {
		t.Fatalf("create scoreboard: %d %v", status, r)
	}
	return r["code"].(string), r["hostToken"].(string)
}

func TestCreateKinds(t *testing.T) {
	srv := newTestServer(t)
	cases := []struct {
		name string
		body any
		want string
	}{
		{"no body", nil, "game"},
		{"empty object", map[string]any{}, "game"},
		{"game", map[string]any{"kind": "game"}, "game"},
		{"unknown kind", map[string]any{"kind": "tournament"}, "game"},
		{"kind not a string", map[string]any{"kind": 5}, "game"},
		{"scoreboard", map[string]any{"kind": "scoreboard"}, "scoreboard"},
	}
	for _, c := range cases {
		status, r := post(t, srv, "/api/create", c.body)
		if status != 200 {
			t.Fatalf("%s: %d %v", c.name, status, r)
		}
		code, _ := r["code"].(string)
		m := openEvents(t, srv, "code="+code+"&role=display").next(t)
		if m["kind"] != c.want {
			t.Errorf("%s: kind %v, want %v", c.name, m["kind"], c.want)
		}
	}
	// A broken body is refused rather than silently making a room.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/create", strings.NewReader("{nope"))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 400 {
		t.Errorf("bad JSON create: %d", res.StatusCode)
	}
}

func TestScoreboardAPIStatusCodes(t *testing.T) {
	srv := newTestServer(t)
	code, ht := scoreboard(t, srv)
	hostCall := func(token string, extra map[string]any) int {
		body := map[string]any{"code": code, "token": token}
		for k, v := range extra {
			body[k] = v
		}
		s, _ := post(t, srv, "/api/host", body)
		return s
	}
	cases := []struct {
		name   string
		token  string
		body   map[string]any
		status int
	}{
		{"add teams", ht, map[string]any{"action": "addTeam", "name": "A\nB"}, 200},
		{"duplicate team", ht, map[string]any{"action": "addTeam", "name": "a"}, 400},
		{"add round", ht, map[string]any{"action": "addRound", "name": "R1"}, 200},
		{"missing round", ht, map[string]any{"action": "setRound", "round": 7}, 400},
		{"screen", ht, map[string]any{"action": "setScreen", "screen": "rounds"}, 200},
		{"bad screen", ht, map[string]any{"action": "setScreen", "screen": "tv"}, 400},
		{"missing team", ht, map[string]any{"action": "adjustScore", "playerId": "nope", "delta": 1}, 404},
		{"undo missing", ht, map[string]any{"action": "undoPoints", "entryId": 42}, 404},
		{"game action", ht, map[string]any{"action": "startGame"}, 400},
		{"wrong token", "nope", map[string]any{"action": "addTeam", "name": "C"}, 403},
		{"no token", "", map[string]any{"action": "addRound"}, 403},
	}
	for _, c := range cases {
		if got := hostCall(c.token, c.body); got != c.status {
			t.Errorf("%s: status %d, want %d", c.name, got, c.status)
		}
	}
	if s, j := post(t, srv, "/api/join", map[string]any{"code": code, "name": "Phone"}); s != 400 || !strings.Contains(j["error"].(string), "scoreboard") {
		t.Errorf("join: %d %v", s, j)
	}
	if s, _ := post(t, srv, "/api/player", map[string]any{"code": code, "token": "x", "action": "buzz"}); s != 403 {
		t.Errorf("player action: %d", s)
	}
}

func TestScoreboardEventStream(t *testing.T) {
	srv := newTestServer(t)
	code, ht := scoreboard(t, srv)
	hostEv := openEvents(t, srv, "code="+code+"&role=host&token="+ht)
	display := openEvents(t, srv, "code="+code+"&role=display")
	if h := hostEv.next(t); h["kind"] != "scoreboard" || h["screen"] != "standings" {
		t.Fatalf("first host event = %v", h)
	}
	display.next(t)

	act := func(body map[string]any) {
		t.Helper()
		body["code"], body["token"] = code, ht
		if s, j := post(t, srv, "/api/host", body); s != 200 {
			t.Fatalf("%v: %d %v", body["action"], s, j)
		}
	}
	act(map[string]any{"action": "addTeam", "name": "Owls"})
	h := hostEv.next(t)
	owls := h["players"].([]any)[0].(map[string]any)
	display.next(t)

	act(map[string]any{"action": "addRound", "name": "Music"})
	hostEv.next(t)
	display.next(t)
	act(map[string]any{"action": "awardPoints", "points": map[string]any{owls["id"].(string): 7}})
	h, d := hostEv.next(t), display.next(t)

	for who, m := range map[string]map[string]any{"host": h, "display": d} {
		p := m["players"].([]any)[0].(map[string]any)
		if p["score"] != 7.0 || p["rounds"].([]any)[0] != 7.0 || m["round"] != 0.0 {
			t.Errorf("%s sees %v (round %v)", who, p, m["round"])
		}
		if rs := m["rounds"].([]any); len(rs) != 1 || rs[0] != "Music" {
			t.Errorf("%s rounds = %v", who, rs)
		}
	}
	if log := h["log"].([]any); len(log) != 1 || log[0].(map[string]any)["reason"] != "Music" {
		t.Errorf("host log = %v", h["log"])
	}
	if log := d["log"].([]any); len(log) != 0 {
		t.Errorf("display log = %v", d["log"])
	}

	act(map[string]any{"action": "setScreen", "screen": "hidden"})
	if d := display.next(t); d["screen"] != "hidden" {
		t.Errorf("display screen = %v", d["screen"])
	}
	hostEv.next(t)

	// Nobody can watch as a player.
	if m := openEvents(t, srv, "code="+code+"&role=player&token=").next(t); m["error"] != "unauthorized" {
		t.Errorf("player stream = %v", m)
	}

	// Ending it tells the screens and removes the room.
	act(map[string]any{"action": "endRoom"})
	if end := display.next(t); end["ended"] != true {
		t.Errorf("display after end = %v", end)
	}
	if s, _ := post(t, srv, "/api/host", map[string]any{"code": code, "token": ht, "action": "addRound"}); s != 404 {
		t.Errorf("action on an ended scoreboard: %d", s)
	}
}
