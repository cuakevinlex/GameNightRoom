// Game Night Room - a real-time game night server.
//
//	go run .                 # serves on http://0.0.0.0:8000
//	go run . -port 3000      # or set the PORT env var
//
// Layout:
//
//	internal/game    room state and game rules (no HTTP)
//	internal/server  HTTP API, live event stream (SSE), CORS, static files
//	web              the frontend, embedded into the binary
//
// Rooms are kept in memory. With -state (or STATE_FILE) they are also saved
// to a JSON file and loaded again on the next start, so a restart doesn't
// lose the game. Without it, restarting the server clears every room.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gamenightroom/internal/game"
	"gamenightroom/internal/server"
	"gamenightroom/web"
)

const (
	roomTTL      = 12 * time.Hour // rooms idle this long are removed
	janitorEvery = 5 * time.Minute
	saveEvery    = time.Second // with -state: the most often the file is rewritten
	drainTimeout = 3 * time.Second
)

func main() {
	defaultPort := 8000
	if p, err := strconv.Atoi(os.Getenv("PORT")); err == nil {
		defaultPort = p
	}
	host := flag.String("host", os.Getenv("HOST"), "address to listen on (default: all interfaces)")
	port := flag.Int("port", defaultPort, "port to listen on (or PORT env var)")
	cors := flag.String("cors", os.Getenv("ALLOWED_ORIGINS"),
		"comma-separated origins allowed to call the API from another site, e.g. https://gamenight.pages.dev (or * for any); or ALLOWED_ORIGINS env var")
	apiOnly := flag.Bool("api-only", false, "don't serve the frontend (when it is hosted elsewhere)")
	lanHost := flag.String("lan-host", os.Getenv("LAN_HOST"),
		"this computer's address on the local network, for join links and QR codes (or LAN_HOST env var; detected automatically outside Docker)")
	publicPort := flag.Int("public-port", envInt("PUBLIC_PORT", 0), "port other devices use to reach this server, if different (e.g. Docker -p 9000:8000)")
	statePath := flag.String("state", os.Getenv("STATE_FILE"),
		"JSON file to save rooms to and load them from on start, e.g. data/rooms.json (or STATE_FILE env var; default: don't save)")
	flag.Parse()

	// Stop cleanly on Ctrl+C or `docker stop`, so the rooms get saved one last time.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store := game.NewStore(roomTTL)
	stopSaving := func() {}
	if *statePath != "" {
		n, err := store.Load(*statePath)
		if err != nil {
			log.Fatalf("can't load saved rooms: %v\n(move the file away to start with no rooms)", err)
		}
		// Save once right away, so a folder we can't write to is noticed now and
		// not when the game is lost.
		if err := store.Save(*statePath); err != nil {
			log.Fatalf("can't save rooms: %v\n(make the folder writable, or start without -state)", err)
		}
		fmt.Printf("Loaded %d saved room(s) from %s\n", n, *statePath)
		stopSaving = startSaving(store, *statePath)
	}
	go store.RunJanitor(ctx, janitorEvery)

	if *publicPort == 0 {
		*publicPort = *port
	}
	lanURL := ""
	switch {
	case *lanHost != "":
		lanURL = fmt.Sprintf("http://%s:%d", *lanHost, *publicPort)
	case inContainer():
		// Inside Docker we only see the container's private address, which other
		// devices can't reach, so don't guess.
	case *host == "":
		if ip := lanIP(); ip != "" {
			lanURL = fmt.Sprintf("http://%s:%d", ip, *publicPort)
		}
	}

	opt := server.Options{Store: store, AllowedOrigins: strings.Split(*cors, ","), LANURL: lanURL}
	if !*apiOnly {
		opt.Frontend = web.Static()
	}

	srv := newHTTPServer(ctx, net.JoinHostPort(*host, strconv.Itoa(*port)), server.New(opt))

	fmt.Printf("Game Night Room running on port %d\n", *port)
	fmt.Printf("  This computer:  http://localhost:%d\n", *publicPort)
	switch {
	case lanURL != "":
		fmt.Printf("  Same Wi-Fi:     %s\n", lanURL)
	case inContainer():
		fmt.Printf("  Same Wi-Fi:     http://<this computer's IP>:%d  (running in Docker: set LAN_HOST to print it; `make run` does this)\n", *publicPort)
	}
	if strings.TrimSpace(*cors) != "" {
		fmt.Printf("  Cross-origin API access allowed for: %s\n", *cors)
	}
	if *statePath != "" {
		fmt.Printf("  Saving rooms to: %s\n", *statePath)
	}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	stop() // a second Ctrl+C stops us at once
	// In this order, a change someone was told had worked is always in the file.
	drain(srv)
	stopSaving()
}

// newHTTPServer returns the web server. Cancelling ctx ends every live stream.
func newHTTPServer(ctx context.Context, addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: live streams stay open.
	}
}

// startSaving keeps the state file up to date until stop is called. stop saves
// one last time before it returns.
func startSaving(store *game.Store, path string) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		store.RunSaver(ctx, path, saveEvery, log.Printf)
		close(done)
	}()
	return func() {
		cancel()
		<-done
	}
}

// drain stops srv after the requests in progress have been answered. Live event
// streams end by themselves, because the server's base context was cancelled.
func drain(srv *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)
	defer cancel()
	if srv.Shutdown(ctx) != nil {
		srv.Close() // something is stuck: don't hold up the last save
	}
}

func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return n
	}
	return def
}

// inContainer reports whether we're running inside Docker.
func inContainer() bool {
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

func lanIP() string {
	conn, err := net.Dial("udp", "10.255.255.255:1") // no packet is sent; this only picks a route
	if err != nil {
		return ""
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}
