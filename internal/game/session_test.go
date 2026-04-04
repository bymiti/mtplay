package game

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/tiennm99/260404/internal/player"
	"github.com/tiennm99/260404/pkg/pb"
)

func newTestPlayer(t *testing.T, id, name string) (*player.Player, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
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

	p := player.New(id, name, 1000, conn)
	cleanup := func() {
		conn.Close()
		srv.Close()
	}
	return p, cleanup
}

func TestSessionTurnOrder(t *testing.T) {
	p1, c1 := newTestPlayer(t, "1", "alice")
	defer c1()
	p2, c2 := newTestPlayer(t, "2", "bob")
	defer c2()

	s := NewSession("test-1", []*player.Player{p1, p2})

	if s.CurrentPlayer().ID != "1" {
		t.Fatalf("expected player 1 to go first, got %s", s.CurrentPlayer().ID)
	}

	// Player 1 makes a move.
	ok := s.ApplyAction("1", &pb.GameAction{ActionType: "move", Data: []byte("x")})
	if !ok {
		t.Fatal("player 1 action should be accepted")
	}

	if s.CurrentPlayer().ID != "2" {
		t.Fatalf("expected player 2's turn, got %s", s.CurrentPlayer().ID)
	}

	// Player 1 tries to go again — should fail.
	ok = s.ApplyAction("1", &pb.GameAction{ActionType: "move", Data: []byte("y")})
	if ok {
		t.Fatal("player 1 should not be able to act on player 2's turn")
	}

	// Player 2 acts.
	ok = s.ApplyAction("2", &pb.GameAction{ActionType: "move", Data: []byte("z")})
	if !ok {
		t.Fatal("player 2 action should be accepted")
	}

	if s.TurnNumber != 3 {
		t.Fatalf("expected turn 3, got %d", s.TurnNumber)
	}
}

func TestSessionEnd(t *testing.T) {
	p1, c1 := newTestPlayer(t, "1", "alice")
	defer c1()
	p2, c2 := newTestPlayer(t, "2", "bob")
	defer c2()

	s := NewSession("test-2", []*player.Player{p1, p2})
	s.End("1", "checkmate", map[string]int32{"1": 1, "2": 0})

	if !s.Done {
		t.Fatal("session should be done after End()")
	}

	// Actions after game over should be rejected.
	ok := s.ApplyAction("1", &pb.GameAction{ActionType: "move", Data: []byte("late")})
	if ok {
		t.Fatal("action after game over should be rejected")
	}
}

func TestManagerCreateAndLookup(t *testing.T) {
	p1, c1 := newTestPlayer(t, "1", "alice")
	defer c1()
	p2, c2 := newTestPlayer(t, "2", "bob")
	defer c2()

	mgr := NewManager()
	mgr.Create("sess-1", []*player.Player{p1, p2})

	s := mgr.GetByPlayer("1")
	if s == nil || s.ID != "sess-1" {
		t.Fatal("expected to find session for player 1")
	}

	s = mgr.GetByPlayer("2")
	if s == nil || s.ID != "sess-1" {
		t.Fatal("expected to find session for player 2")
	}

	s = mgr.GetByPlayer("999")
	if s != nil {
		t.Fatal("expected nil for unknown player")
	}

	mgr.Remove("sess-1")
	s = mgr.GetByPlayer("1")
	if s != nil {
		t.Fatal("expected nil after session removal")
	}
}
