package matchmaking

import (
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tiennm99dev/mtplay/internal/game"
	"github.com/tiennm99dev/mtplay/internal/game/nim"
	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/internal/player/playertest"
)

type recorder struct {
	mu      sync.Mutex
	matches [][]string
	err     error
}

func (r *recorder) onMatch(players []*player.Player, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, len(players))
	for i, p := range players {
		ids[i] = p.ID
	}
	r.matches = append(r.matches, ids)
	return r.err
}

func (r *recorder) got() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]string(nil), r.matches...)
}

func newMM(r *recorder) *Matchmaker {
	return New(Config{OnMatch: r.onMatch, Interval: time.Second})
}

func newPlayer(t *testing.T, id string, elo int32) *player.Player {
	p, _ := playertest.NewPlayer(t, id, id)
	p.SetElo(elo)
	return p
}

// queueAt enqueues p as if it had waited for wait.
func queueAt(m *Matchmaker, p *player.Player, wait time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queue[p.ID] = &entry{player: p, elo: p.Elo(), queuedAt: time.Now().Add(-wait)}
}

func TestEnqueueDequeue(t *testing.T) {
	r := &recorder{}
	m := newMM(r)
	m.Enqueue(newPlayer(t, "1", 1000))
	if m.Len() != 1 {
		t.Fatalf("len = %d", m.Len())
	}
	if !m.Dequeue("1") || m.Dequeue("1") {
		t.Fatal("Dequeue should report membership once")
	}
	m.tick()
	if len(r.got()) != 0 {
		t.Fatal("should not have matched")
	}
}

// Queueing again must not reset the wait time that widens the range.
func TestEnqueueAgainKeepsWaitTime(t *testing.T) {
	m := newMM(&recorder{})
	p := newPlayer(t, "1", 1000)
	queueAt(m, p, 10*time.Second)
	m.Enqueue(p)
	m.mu.Lock()
	waited := time.Since(m.queue["1"].queuedAt)
	m.mu.Unlock()
	if waited < 10*time.Second {
		t.Fatalf("wait time reset to %v", waited)
	}
}

func TestMatchWithinRange(t *testing.T) {
	r := &recorder{}
	m := newMM(r)
	m.Enqueue(newPlayer(t, "1", 1000))
	m.Enqueue(newPlayer(t, "2", 1050))
	m.tick()
	if got := r.got(); len(got) != 1 || len(got[0]) != 2 {
		t.Fatalf("matches = %v", got)
	}
	if m.Len() != 0 {
		t.Fatal("matched players should leave the queue")
	}
}

func TestNoMatchOutOfRange(t *testing.T) {
	r := &recorder{}
	m := newMM(r)
	m.Enqueue(newPlayer(t, "1", 1000))
	m.Enqueue(newPlayer(t, "2", 1500))
	m.tick()
	if len(r.got()) != 0 {
		t.Fatal("players 500 apart should not match on the first tick")
	}
}

func TestRangeExpansion(t *testing.T) {
	r := &recorder{}
	m := newMM(r)
	queueAt(m, newPlayer(t, "1", 1000), 10*time.Second)
	queueAt(m, newPlayer(t, "2", 1300), 10*time.Second)
	m.tick()
	if len(r.got()) != 1 {
		t.Fatal("expected match after range expansion")
	}
}

// A long-waiting player's wide range must apply whichever way the pair is
// visited, so the result never depends on map order.
func TestRangeIsSymmetric(t *testing.T) {
	for i := 0; i < 20; i++ {
		r := &recorder{}
		m := newMM(r)
		queueAt(m, newPlayer(t, "old", 1000), 20*time.Second) // range 500
		queueAt(m, newPlayer(t, "new", 1300), 0)              // range 100
		m.tick()
		if len(r.got()) != 1 {
			t.Fatalf("iteration %d: long-waiting player was skipped", i)
		}
		if r.got()[0][0] != "old" {
			t.Fatalf("longest-waiting player should move first, got %v", r.got()[0])
		}
	}
}

func TestPicksClosestRating(t *testing.T) {
	for i := 0; i < 20; i++ {
		r := &recorder{}
		m := newMM(r)
		queueAt(m, newPlayer(t, "c", 1000), 3*time.Second)
		queueAt(m, newPlayer(t, "d", 1099), 2*time.Second)
		queueAt(m, newPlayer(t, "e", 1000), time.Second)
		m.tick()
		got := r.got()
		if len(got) != 1 || got[0][0] != "c" || got[0][1] != "e" {
			t.Fatalf("iteration %d: matches = %v, want [[c e]]", i, got)
		}
	}
}

// Extreme ratings must not overflow the difference into a false match.
func TestExtremeRatingsDoNotOverflow(t *testing.T) {
	r := &recorder{}
	m := newMM(r)
	m.Enqueue(newPlayer(t, "hi", math.MaxInt32))
	m.Enqueue(newPlayer(t, "lo", -1))
	m.tick()
	if len(r.got()) != 0 {
		t.Fatal("ratings MaxInt32 and -1 must not match")
	}
}

// A player who disconnected is dropped, and a refused match puts the
// still-connected player back in the queue.
func TestFailedMatchRequeuesConnectedPlayers(t *testing.T) {
	r := &recorder{err: errors.New("player gone")}
	m := newMM(r)
	alive := newPlayer(t, "alive", 1000)
	gone := newPlayer(t, "gone", 1000)
	queueAt(m, alive, 5*time.Second)
	m.Enqueue(gone)
	gone.Close()

	m.tick()
	if len(r.got()) != 0 {
		t.Fatal("closed player should be dropped before matching")
	}
	if m.Len() != 1 {
		t.Fatalf("queue len = %d, want 1", m.Len())
	}

	other := newPlayer(t, "other", 1000)
	m.Enqueue(other)
	m.tick()
	if len(r.got()) != 1 {
		t.Fatal("expected a match attempt")
	}
	if m.Len() != 2 {
		t.Fatalf("refused match should requeue both live players, len = %d", m.Len())
	}
	m.mu.Lock()
	waited := time.Since(m.queue["alive"].queuedAt)
	m.mu.Unlock()
	if waited < 5*time.Second {
		t.Fatal("requeued player lost its wait time")
	}
}

func TestPlayersInGameAreNotMatched(t *testing.T) {
	r := &recorder{}
	m := New(Config{OnMatch: r.onMatch, Interval: time.Second, InGame: func(id string) bool { return id == "busy" }})
	m.Enqueue(newPlayer(t, "busy", 1000))
	m.Enqueue(newPlayer(t, "free", 1000))
	m.tick()
	if len(r.got()) != 0 || m.Len() != 1 {
		t.Fatalf("in-game player matched or kept: matches=%v len=%d", r.got(), m.Len())
	}
}

func TestLoopMatchesAndStops(t *testing.T) {
	done := make(chan struct{}, 1)
	m := New(Config{Interval: 10 * time.Millisecond, OnMatch: func([]*player.Player, string) error {
		done <- struct{}{}
		return nil
	}})
	m.Start()
	defer m.Stop()
	m.Enqueue(newPlayer(t, "1", 1000))
	m.Enqueue(newPlayer(t, "2", 1000))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("loop did not match")
	}
	m.Stop()
	m.Stop() // idempotent
}

func TestGenerateSessionID(t *testing.T) {
	id := generateSessionID(42)
	if !strings.HasPrefix(id, "game-") || !strings.HasSuffix(id, "-42") {
		t.Fatalf("unexpected session ID %s", id)
	}
}

// Matching a player who stopped reading must not hold the queue lock: later
// Enqueue, Dequeue and ticks still return promptly.
func TestStalledPlayerDoesNotStallMatchmaking(t *testing.T) {
	games := game.NewManager(nim.New)
	m := New(Config{
		Interval: time.Second,
		InGame:   func(id string) bool { return games.GetByPlayer(id) != nil },
		OnMatch: func(players []*player.Player, id string) error {
			_, err := games.Create(id, players)
			return err
		},
	})
	conn := playertest.NewConn()
	conn.Stall = true
	stalled := player.New("stalled", "s", player.DefaultElo, conn)
	t.Cleanup(stalled.Close)
	m.Enqueue(stalled)
	m.Enqueue(newPlayer(t, "ok", 1000))

	done := make(chan struct{})
	go func() {
		m.tick()
		m.Enqueue(newPlayer(t, "x", 1000))
		m.Dequeue("x")
		m.tick()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("matchmaking blocked by a stalled player")
	}
	if games.Count() != 1 {
		t.Fatalf("expected the match to start, sessions=%d", games.Count())
	}
}

// A panicking match start is logged and dropped; matchmaking carries on.
func TestPanickingMatchKeepsMatchmaking(t *testing.T) {
	calls := 0
	m := New(Config{Interval: time.Second, OnMatch: func(players []*player.Player, _ string) error {
		calls++
		if players[0].ID == "p1" || players[1].ID == "p1" {
			panic("buggy game")
		}
		return nil
	}})
	queueAt(m, newPlayer(t, "p1", 1000), 2*time.Second)
	queueAt(m, newPlayer(t, "p2", 1000), 2*time.Second)
	m.Enqueue(newPlayer(t, "p3", 1000))
	m.Enqueue(newPlayer(t, "p4", 1000))
	m.tick()
	if calls != 2 {
		t.Fatalf("OnMatch calls = %d, want 2 (the second pair still matched)", calls)
	}
	if m.Len() != 0 {
		t.Fatalf("panicked pair requeued: len = %d", m.Len())
	}
}
