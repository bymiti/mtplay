// Command server runs the mtplay game server.
package main

import (
	"log"
	"os"

	"github.com/tiennm99dev/mtplay/internal/game/nim"
	"github.com/tiennm99dev/mtplay/internal/server"
)

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}

	cfg, err := server.EnvConfig()
	if err != nil {
		log.Fatal(err)
	}
	cfg.Game = nim.New

	srv := server.New(cfg)
	defer srv.Stop()

	if err := server.ListenAndServe(addr, srv); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
