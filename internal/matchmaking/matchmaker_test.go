package matchmaking

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tiennm99/260404/internal/player"
)

// newTestPlayer creates a player with a real WebSocket connection for testing.
func newTestPlayer(t *testing.T, id, name string, elo int32) (*player.Player, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		// drain messages to avoid blocking writes
		go func() {
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		}()
	}))

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	p := player.New(id, name, elo, conn)
	cleanup := func() {
		conn.Close()
		srv.Close()
	}
	return p, cleanup
}

func TestEnqueueDequeue(t *testing.T) {
	matched := false
	mm := New(func(players []*player.Player, sessionID string) {
		matched = true
	})

	p1, c1 := newTestPlayer(t, "1", "alice", 1000)
	defer c1()

	mm.Enqueue(p1, 1000)

	mm.mu.Lock()
	if len(mm.queue) != 1 {
		t.Fatalf("expected 1 in queue, got %d", len(mm.queue))
	}
	mm.mu.Unlock()

	mm.Dequeue("1")

	mm.mu.Lock()
	if len(mm.queue) != 0 {
		t.Fatalf("expected 0 in queue, got %d", len(mm.queue))
	}
	mm.mu.Unlock()

	if matched {
		t.Fatal("should not have matched")
	}
}

func TestMatchWithinRange(t *testing.T) {
	done := make(chan []*player.Player, 1)

	mm := New(func(players []*player.Player, sessionID string) {
		done <- players
	})

	p1, c1 := newTestPlayer(t, "1", "alice", 1000)
	defer c1()
	p2, c2 := newTestPlayer(t, "2", "bob", 1050)
	defer c2()

	mm.Enqueue(p1, 1000)
	mm.Enqueue(p2, 1050)

	// Manually tick instead of waiting for the loop.
	mm.tick()

	select {
	case matchedPlayers := <-done:
		if len(matchedPlayers) != 2 {
			t.Fatalf("expected 2 matched players, got %d", len(matchedPlayers))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected match, timed out")
	}

	mm.mu.Lock()
	if len(mm.queue) != 0 {
		t.Fatalf("matched players should be removed from queue, got %d", len(mm.queue))
	}
	mm.mu.Unlock()
}

func TestNoMatchOutOfRange(t *testing.T) {
	matched := false
	mm := New(func(players []*player.Player, sessionID string) {
		matched = true
	})

	p1, c1 := newTestPlayer(t, "1", "alice", 1000)
	defer c1()
	p2, c2 := newTestPlayer(t, "2", "bob", 1500)
	defer c2()

	mm.Enqueue(p1, 1000)
	mm.Enqueue(p2, 1500)

	mm.tick()

	if matched {
		t.Fatal("should not match players 500 ELO apart on first tick")
	}
}

func TestRangeExpansion(t *testing.T) {
	done := make(chan []*player.Player, 1)

	mm := New(func(players []*player.Player, sessionID string) {
		done <- players
	})

	p1, c1 := newTestPlayer(t, "1", "alice", 1000)
	defer c1()
	p2, c2 := newTestPlayer(t, "2", "bob", 1300)
	defer c2()

	// Backdate queue time to simulate waiting.
	mm.mu.Lock()
	mm.queue["1"] = &entry{player: p1, elo: 1000, queuedAt: time.Now().Add(-10 * time.Second)}
	mm.queue["2"] = &entry{player: p2, elo: 1300, queuedAt: time.Now().Add(-10 * time.Second)}
	mm.mu.Unlock()

	mm.tick()

	select {
	case matchedPlayers := <-done:
		if len(matchedPlayers) != 2 {
			t.Fatalf("expected 2 matched players, got %d", len(matchedPlayers))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected match after range expansion, timed out")
	}
}

func TestGenerateSessionID(t *testing.T) {
	id := generateSessionID(42)
	if id == "" {
		t.Fatal("session ID should not be empty")
	}
	if !strings.HasPrefix(id, "game-") {
		t.Fatalf("session ID should start with 'game-', got %s", id)
	}
	if !strings.HasSuffix(id, "-42") {
		t.Fatalf("session ID should end with counter, got %s", id)
	}
}
