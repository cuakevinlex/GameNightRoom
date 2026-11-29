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
// All state is kept in memory, so restarting the server clears every room.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"gamenightroom/internal/game"
	"gamenightroom/internal/server"
	"gamenightroom/web"
)

const (
	roomTTL      = 12 * time.Hour // rooms idle this long are removed
	janitorEvery = 5 * time.Minute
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
	flag.Parse()

	store := game.NewStore(roomTTL)
	go store.RunJanitor(context.Background(), janitorEvery)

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

	srv := &http.Server{
		Addr:              net.JoinHostPort(*host, strconv.Itoa(*port)),
		Handler:           server.New(opt),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: live event streams stay open indefinitely.
	}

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
	log.Fatal(srv.ListenAndServe())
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
