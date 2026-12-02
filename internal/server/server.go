// Package server wires the framework into an HTTP server: the lobby, the
// Elo matchmaker and game sessions behind /ws, plus /health and an optional
// static client. A game's command only picks its rules and settings.
package server

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tiennm99dev/mtplay/internal/game"
	"github.com/tiennm99dev/mtplay/internal/lobby"
	"github.com/tiennm99dev/mtplay/internal/matchmaking"
	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/internal/ws"
)

// Config holds what New needs. Only Game is required.
type Config struct {
	// Game builds the rules for each match.
	Game game.Factory
	// TickInterval is how often the matchmaker scans the queue; zero uses
	// the matchmaker's default.
	TickInterval time.Duration
	// TurnTimeout is how long a player has for each move before forfeiting;
	// zero uses game.DefaultTurnTimeout and a negative value means no limit.
	TurnTimeout time.Duration
	// AllowedOrigins lists extra browser origins allowed on /ws.
	AllowedOrigins []string
	// MaxConns and MaxConnsPerIP cap open /ws connections in total and per
	// client address; zero uses ws.DefaultMaxConns and
	// ws.DefaultMaxConnsPerIP, and a negative value means no cap.
	MaxConns      int
	MaxConnsPerIP int
	// ClientIPHeader, when set, names the header (such as X-Real-IP) that a
	// reverse proxy in front of the server fills with the client's address,
	// for the per-address cap. Leave it empty when clients connect directly,
	// since they could spoof it.
	ClientIPHeader string
	// Static, when set, is served at /, such as a built browser client.
	Static fs.FS
}

// Server is the wired framework. Mux serves /ws, /health and Static; a
// command may add routes to it before serving.
type Server struct {
	Mux   *http.ServeMux
	Games *game.Manager
	Lobby *lobby.Manager

	matchmaker *matchmaking.Matchmaker
}

// New wires the subsystems and starts the matchmaker; call Stop when done.
// Hooks added to Games with OnGameOver run alongside the framework's own.
func New(cfg Config) *Server {
	lobbyMgr := lobby.NewManager()
	gameMgr := game.NewManager(cfg.Game)
	if cfg.TurnTimeout != 0 {
		gameMgr.SetTurnTimeout(cfg.TurnTimeout)
	}

	mm := matchmaking.New(matchmaking.Config{
		Interval: cfg.TickInterval,
		InGame:   func(id string) bool { return gameMgr.GetByPlayer(id) != nil },
		OnMatch: func(players []*player.Player, sessionID string) error {
			if _, err := gameMgr.Create(sessionID, players); err != nil {
				log.Printf("match %s not started: %v", sessionID, err)
				// The players were told the game failed; queueing them
				// again would only fail again.
				if errors.Is(err, game.ErrGameFailed) {
					return nil
				}
				return err
			}
			log.Printf("match created: session=%s players=%d", sessionID, len(players))
			return nil
		},
	})
	mm.Start()

	mux := http.NewServeMux()
	wsHandler := ws.NewHandler(lobbyMgr, mm, gameMgr, cfg.AllowedOrigins)
	wsHandler.SetConnectionLimits(orDefault(cfg.MaxConns, ws.DefaultMaxConns), orDefault(cfg.MaxConnsPerIP, ws.DefaultMaxConnsPerIP))
	wsHandler.SetClientIPHeader(cfg.ClientIPHeader)
	mux.Handle("/ws", wsHandler)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	if cfg.Static != nil {
		mux.Handle("/", http.FileServerFS(cfg.Static))
	}
	return &Server{Mux: mux, Games: gameMgr, Lobby: lobbyMgr, matchmaker: mm}
}

// orDefault maps a Config cap to a ws one: zero means def, negative none.
func orDefault(v, def int) int {
	if v == 0 {
		return def
	}
	return max(v, 0)
}

// ServeHTTP serves the mux.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Mux.ServeHTTP(w, r)
}

// Stop stops the matchmaker.
func (s *Server) Stop() {
	s.matchmaker.Stop()
}

// ListenAndServe serves h on addr until SIGINT or SIGTERM, then closes the
// server and returns nil.
func ListenAndServe(addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		if _, ok := <-sigCh; ok {
			log.Println("shutting down...")
			_ = srv.Close()
		}
	}()
	// Stop delivery before closing, so no signal is sent on a closed channel.
	defer func() {
		signal.Stop(sigCh)
		close(sigCh)
	}()

	log.Printf("listening on %s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// EnvDuration reads a duration such as "45s" from the environment variable
// key; it returns 0 when the variable is unset or empty.
func EnvDuration(key string) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return d, nil
}

// EnvInt reads an integer from the environment variable key; it returns 0
// when the variable is unset or empty.
func EnvInt(key string) (int, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return n, nil
}

// EnvConfig fills the settings every game's command reads from the
// environment: TURN_TIMEOUT, ALLOWED_ORIGINS, MAX_CONNS, MAX_CONNS_PER_IP
// and CLIENT_IP_HEADER. The caller sets Game and the rest.
func EnvConfig() (Config, error) {
	var cfg Config
	var err error
	if cfg.TurnTimeout, err = EnvDuration("TURN_TIMEOUT"); err != nil {
		return cfg, err
	}
	if cfg.MaxConns, err = EnvInt("MAX_CONNS"); err != nil {
		return cfg, err
	}
	if cfg.MaxConnsPerIP, err = EnvInt("MAX_CONNS_PER_IP"); err != nil {
		return cfg, err
	}
	cfg.AllowedOrigins = SplitList(os.Getenv("ALLOWED_ORIGINS"))
	cfg.ClientIPHeader = strings.TrimSpace(os.Getenv("CLIENT_IP_HEADER"))
	return cfg, nil
}

// SplitList parses a comma-separated value, such as ALLOWED_ORIGINS,
// dropping blanks. It returns nil for an empty list.
func SplitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
