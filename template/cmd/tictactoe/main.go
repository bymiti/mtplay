// Command tictactoe serves the tic-tac-toe template: the browser client and
// the mtplay WebSocket endpoint on one port.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/tiennm99dev/mtplay/internal/server"
	"github.com/tiennm99dev/mtplay/template/client"
	"github.com/tiennm99dev/mtplay/template/tictactoe"
)

const (
	defaultAddr = ":18080"
	// tickInterval scans the queue often, so two waiting players meet fast.
	tickInterval = 500 * time.Millisecond
)

// newServer wires the framework with tic-tac-toe rules and cfg's settings,
// and serves the built client (cfg.Static) at /; a nil Static serves a hint
// to build it.
func newServer(cfg server.Config) *server.Server {
	cfg.Game = tictactoe.New
	srv := server.New(cfg)
	if cfg.Static == nil {
		srv.Mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "client not built: run `npm ci && npm run build` in template/client, then restart",
				http.StatusServiceUnavailable)
		})
	}
	return srv
}

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = defaultAddr
	}
	cfg, err := server.EnvConfig()
	if err != nil {
		log.Fatal(err)
	}
	cfg.TickInterval = tickInterval
	if static, ok := client.Dist(); ok {
		cfg.Static = static
	} else {
		log.Print("client not built: run `npm ci && npm run build` in template/client")
	}

	srv := newServer(cfg)
	defer srv.Stop()

	if err := server.ListenAndServe(addr, srv); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
