package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gamenightroom/internal/game"
	"gamenightroom/internal/server"
)

// Points given just as the server is told to stop are answered with "ok", so
// they have to be in the file. Open live streams don't hold up the exit.
func TestStoppingLosesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rooms.json")
	store := game.NewStore(time.Hour)
	stopSaving := startSaving(store, path)
	room, err := store.Create()
	if err != nil {
		t.Fatal(err)
	}
	ann, err := room.Join("Ann")
	if err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithCancel(context.Background()) // stop stands in for `docker stop`
	defer stop()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newHTTPServer(ctx, "", server.New(server.Options{Store: store}))
	go srv.Serve(ln)

	stream, err := http.Get("http://" + ln.Addr().String() + "/api/events?role=display&code=" + room.Code())
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()

	// The host's request is half way in when the signal comes.
	body := fmt.Sprintf(`{"code":%q,"token":%q,"action":"adjustScore","playerId":%q,"delta":4321}`, room.Code(), room.HostToken(), ann["playerId"])
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /api/host HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n%s", len(body), body[:20])
	time.Sleep(50 * time.Millisecond)

	stop()
	start := time.Now()
	drained := make(chan time.Duration)
	go func() {
		drain(srv)
		drained <- time.Since(start)
	}()
	time.Sleep(100 * time.Millisecond)
	fmt.Fprint(conn, body[20:])
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("request in progress: %v %v", res, err)
	}
	if took := <-drained; took >= drainTimeout {
		t.Errorf("stopping took %v: something held it up", took)
	}
	if _, err := io.Copy(io.Discard, stream.Body); err != nil {
		t.Errorf("the live stream should end cleanly: %v", err)
	}

	stopSaving()
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `"score": 4321`) {
		t.Fatalf("the points aren't in the file (%v):\n%s", err, data)
	}
}
