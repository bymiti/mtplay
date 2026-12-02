package game_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tiennm99dev/mtplay/internal/game"
	"github.com/tiennm99dev/mtplay/internal/game/nim"
	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/internal/player/playertest"
	"github.com/tiennm99dev/mtplay/pkg/pb"
)

func take(n byte) *pb.GameAction {
	return &pb.GameAction{ActionType: nim.ActionTake, Data: []byte{n}}
}

type pair struct {
	a, b   *player.Player
	ca, cb *playertest.Conn
}

func newPair(t *testing.T) pair {
	a, ca := playertest.NewPlayer(t, "a", "alice")
	b, cb := playertest.NewPlayer(t, "b", "bob")
	return pair{a, b, ca, cb}
}

func gameOvers(c *playertest.Conn) int { return c.Count(playertest.IsGameOver) }

// playToEnd takes 3 stones per turn (alice, bob, ...) until the pile is gone;
// with 21 stones alice takes the last one.
func playToEnd(t *testing.T, m *game.Manager, p pair) {
	t.Helper()
	ids := []string{p.a.ID, p.b.ID}
	for i := 0; i < nim.StartPile/nim.MaxTake; i++ {
		if err := m.Act(ids[i%2], take(nim.MaxTake)); err != nil {
			t.Fatalf("move %d: %v", i, err)
		}
	}
}

func TestCreateSendsMatchFoundThenState(t *testing.T) {
	m := game.NewManager(nim.New)
	p := newPair(t)
	s, err := m.Create("s1", []*player.Player{p.a, p.b})
	if err != nil {
		t.Fatal(err)
	}
	if s.CurrentPlayer().ID != "a" || s.TurnNumber() != 1 || m.GetByPlayer("b") != s {
		t.Fatal("unexpected initial session")
	}
	for _, c := range []*playertest.Conn{p.ca, p.cb} {
		st := c.WaitFor(t, playertest.IsGameState)
		msgs := c.Messages()
		if msgs[0].GetMatchFound() == nil || msgs[0].GetMatchFound().GetSessionId() != "s1" {
			t.Fatalf("first message should be MatchFound, got %v", msgs[0])
		}
		if len(msgs[0].GetMatchFound().GetPlayers()) != 2 {
			t.Fatal("MatchFound should list both players")
		}
		if st.GetGameState().GetCurrentTurn() != "a" || st.GetGameState().GetTurnNumber() != 1 {
			t.Fatalf("unexpected opening state %v", st)
		}
	}
}

func TestActEnforcesTurnsAndRules(t *testing.T) {
	m := game.NewManager(nim.New)
	p := newPair(t)
	s, _ := m.Create("s1", []*player.Player{p.a, p.b})

	if err := m.Act("b", take(1)); !errors.Is(err, game.ErrNotYourTurn) {
		t.Fatalf("got %v, want ErrNotYourTurn", err)
	}
	if err := m.Act("a", take(4)); !errors.Is(err, nim.ErrInvalidMove) {
		t.Fatalf("got %v, want ErrInvalidMove", err)
	}
	if s.CurrentPlayer().ID != "a" {
		t.Fatal("rejected move must not pass the turn")
	}
	if err := m.Act("a", take(2)); err != nil {
		t.Fatal(err)
	}
	if s.CurrentPlayer().ID != "b" || s.TurnNumber() != 2 {
		t.Fatal("turn should pass to b")
	}
	if err := m.Act("nobody", take(1)); !errors.Is(err, game.ErrNotInGame) {
		t.Fatalf("got %v, want ErrNotInGame", err)
	}
}

func TestWinEndsSessionAndUpdatesRatings(t *testing.T) {
	m := game.NewManager(nim.New)
	p := newPair(t)
	s, _ := m.Create("s1", []*player.Player{p.a, p.b})
	playToEnd(t, m, p)

	for _, c := range []*playertest.Conn{p.ca, p.cb} {
		over := c.WaitFor(t, playertest.IsGameOver).GetGameOver()
		if over.GetWinnerId() != "a" || over.GetSessionId() != "s1" {
			t.Fatalf("unexpected GameOver %v", over)
		}
		if over.GetScores()["a"] != 1016 || over.GetScores()["b"] != 984 {
			t.Fatalf("unexpected rating scores %v", over.GetScores())
		}
	}
	if !s.Done() || m.GetByPlayer("a") != nil || m.GetByPlayer("b") != nil || m.Count() != 0 {
		t.Fatal("finished session should be removed")
	}
	if p.a.Elo() != 1016 || p.b.Elo() != 984 {
		t.Fatalf("ratings not updated: %d %d", p.a.Elo(), p.b.Elo())
	}
	if err := m.Act("b", take(1)); !errors.Is(err, game.ErrNotInGame) {
		t.Fatalf("got %v after game over", err)
	}
}

func TestStateMessagesArriveInTurnOrder(t *testing.T) {
	m := game.NewManager(nim.New)
	p := newPair(t)
	_, _ = m.Create("s1", []*player.Player{p.a, p.b})
	playToEnd(t, m, p)
	for _, c := range []*playertest.Conn{p.ca, p.cb} {
		c.WaitFor(t, playertest.IsGameOver)
		var last int32
		for _, e := range c.Messages() {
			if gs := e.GetGameState(); gs != nil {
				if gs.GetTurnNumber() != last+1 {
					t.Fatalf("turn %d after %d", gs.GetTurnNumber(), last)
				}
				last = gs.GetTurnNumber()
			}
		}
	}
}

// The state sent with the winning move names nobody to move.
func TestLastStateNamesNoTurn(t *testing.T) {
	m := game.NewManager(nim.New)
	p := newPair(t)
	_, _ = m.Create("s1", []*player.Player{p.a, p.b})
	playToEnd(t, m, p)
	for _, c := range []*playertest.Conn{p.ca, p.cb} {
		c.WaitFor(t, playertest.IsGameOver)
		var states []*pb.GameState
		for _, e := range c.Messages() {
			if gs := e.GetGameState(); gs != nil {
				states = append(states, gs)
			}
		}
		for i, gs := range states {
			last := i == len(states)-1
			if (gs.GetCurrentTurn() == "") != last {
				t.Fatalf("state %d of %d has turn %q", i+1, len(states), gs.GetCurrentTurn())
			}
		}
	}
}

func TestOnGameOverRunsEveryHook(t *testing.T) {
	m := game.NewManager(nim.New)
	var mu sync.Mutex
	var calls []string
	for _, name := range []string{"first", "second"} {
		m.OnGameOver(func(s *game.Session) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, name+":"+s.ID)
		})
	}
	p := newPair(t)
	_, _ = m.Create("s1", []*player.Player{p.a, p.b})
	m.Forfeit("a")
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 || calls[0] != "first:s1" || calls[1] != "second:s1" {
		t.Fatalf("hooks ran as %v", calls)
	}
}

// A panicking hook is contained: the hooks after it still run, and on the
// turn-timer goroutine it does not crash the process.
func TestPanickingHookIsContained(t *testing.T) {
	m := game.NewManager(nim.New)
	m.SetTurnTimeout(20 * time.Millisecond)
	ran := make(chan string, 1)
	m.OnGameOver(func(*game.Session) { panic("hook bug") })
	m.OnGameOver(func(s *game.Session) { ran <- s.ID })
	p := newPair(t)
	if _, err := m.Create("s1", []*player.Player{p.a, p.b}); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-ran:
		if id != "s1" {
			t.Fatalf("hook ran for %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the hook after the panicking one did not run")
	}
	over := p.cb.WaitFor(t, playertest.IsGameOver).GetGameOver()
	if over.GetReason() != game.ReasonTimeout || m.Count() != 0 {
		t.Fatalf("GameOver %v, count %d", over, m.Count())
	}
}

func TestForfeitAwardsOpponent(t *testing.T) {
	m := game.NewManager(nim.New)
	p := newPair(t)
	_, _ = m.Create("s1", []*player.Player{p.a, p.b})

	m.Forfeit("a")
	m.Forfeit("a")
	over := p.cb.WaitFor(t, playertest.IsGameOver).GetGameOver()
	if over.GetWinnerId() != "b" || over.GetReason() != game.ReasonForfeit {
		t.Fatalf("unexpected GameOver %v", over)
	}
	if m.Count() != 0 || m.GetByPlayer("b") != nil {
		t.Fatal("forfeited session should be removed")
	}
	time.Sleep(20 * time.Millisecond)
	if gameOvers(p.cb) != 1 {
		t.Fatalf("GameOver sent %d times", gameOvers(p.cb))
	}
	m.Forfeit("nobody") // no session: no-op
}

// A winning move and a disconnect racing must produce exactly one GameOver.
func TestWinAndForfeitRaceEndOnce(t *testing.T) {
	for i := 0; i < 50; i++ {
		m := game.NewManager(nim.New)
		p := newPair(t)
		_, _ = m.Create("s", []*player.Player{p.a, p.b})
		ids := []string{"a", "b"}
		for j := 0; j < nim.StartPile/nim.MaxTake-1; j++ {
			if err := m.Act(ids[j%2], take(nim.MaxTake)); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _ = m.Act("a", take(nim.MaxTake)) }()
		go func() { defer wg.Done(); m.Forfeit("b") }()
		wg.Wait()
		p.ca.WaitFor(t, playertest.IsGameOver)
		time.Sleep(5 * time.Millisecond)
		if n := gameOvers(p.ca); n != 1 {
			t.Fatalf("iteration %d: %d GameOver messages", i, n)
		}
		// The Elo update is zero-sum, so check the exact ratings: applied
		// twice, the winner would be above 1016.
		winner, loser := p.a, p.b
		if p.ca.WaitFor(t, playertest.IsGameOver).GetGameOver().GetWinnerId() == "b" {
			winner, loser = p.b, p.a
		}
		if winner.Elo() != 1016 || loser.Elo() != 984 {
			t.Fatalf("iteration %d: ratings %d (winner) %d, want 1016 984 applied once", i, winner.Elo(), loser.Elo())
		}
		if m.Count() != 0 {
			t.Fatal("session not removed")
		}
	}
}

func TestCreateRejectsDisconnectedPlayer(t *testing.T) {
	m := game.NewManager(nim.New)
	p := newPair(t)
	p.a.Close()
	if _, err := m.Create("s1", []*player.Player{p.a, p.b}); !errors.Is(err, game.ErrPlayerGone) {
		t.Fatalf("got %v, want ErrPlayerGone", err)
	}
	if m.Count() != 0 || p.cb.Count(playertest.IsMatchFound) != 0 {
		t.Fatal("failed Create must have no side effects")
	}
}

// A player already in a game cannot be put into a second one, so the first
// session can never be orphaned.
func TestCreateRejectsPlayerAlreadyInGame(t *testing.T) {
	m := game.NewManager(nim.New)
	p := newPair(t)
	c, _ := playertest.NewPlayer(t, "c", "carol")
	s1, _ := m.Create("s1", []*player.Player{p.a, p.b})
	if _, err := m.Create("s2", []*player.Player{p.a, c}); !errors.Is(err, game.ErrAlreadyInGame) {
		t.Fatalf("got %v, want ErrAlreadyInGame", err)
	}
	if m.GetByPlayer("a") != s1 || m.GetByPlayer("c") != nil {
		t.Fatal("existing mapping must be kept")
	}
}

func TestRatingsForUnevenAndDrawnGames(t *testing.T) {
	// A draw between equals changes nothing; a draw against a stronger
	// player gains rating. Driven through a game that ends in a draw.
	draw := func(_ []string) game.Game { return &drawGame{} }
	m := game.NewManager(draw)
	p := newPair(t)
	p.b.SetElo(1400)
	_, _ = m.Create("s", []*player.Player{p.a, p.b})
	if err := m.Act("a", &pb.GameAction{}); err != nil {
		t.Fatal(err)
	}
	over := p.ca.WaitFor(t, playertest.IsGameOver).GetGameOver()
	if over.GetWinnerId() != "" {
		t.Fatalf("draw should have no winner, got %q", over.GetWinnerId())
	}
	if p.a.Elo() <= 1000 || p.b.Elo() >= 1400 {
		t.Fatalf("draw vs stronger player should move ratings together: %d %d", p.a.Elo(), p.b.Elo())
	}
}

type drawGame struct{ moved bool }

func (d *drawGame) Apply(string, *pb.GameAction) error { d.moved = true; return nil }
func (d *drawGame) State() []byte                      { return nil }
func (d *drawGame) Result() (bool, string, string)     { return d.moved, "", "draw" }

// sendQueue is player's outbound queue size (sendBuffer in package player).
const sendQueue = 64

// A client that re-queues as soon as GameOver arrives must not still be
// seen as in a game, so GameOver is sent only after the session is removed.
//
// Send only queues, so the test observes the moment GameOver is sent: b's
// connection stalls with its queue filled so that GameOver is the message
// that overflows it. That Send closes b on the ending goroutine, and the
// close hook checks the session mapping right then.
func TestGameOverArrivesAfterSessionRemoval(t *testing.T) {
	for _, forfeit := range []bool{false, true} {
		t.Run(map[bool]string{false: "win", true: "forfeit"}[forfeit], func(t *testing.T) {
			gameOverAfterRemoval(t, forfeit)
		})
	}
}

func gameOverAfterRemoval(t *testing.T, forfeit bool) {
	m := game.NewManager(nim.New)
	a, _ := playertest.NewPlayer(t, "a", "alice")
	cb := playertest.NewConn()
	cb.Stall = true
	var mu sync.Mutex
	checked, registered := false, false
	cb.OnClose = func() {
		mu.Lock()
		defer mu.Unlock()
		checked, registered = true, m.GetByPlayer("b") != nil
	}
	b := player.New("b", "bob", player.DefaultElo, cb)
	t.Cleanup(b.Close)
	if _, err := m.Create("s1", []*player.Player{a, b}); err != nil {
		t.Fatal(err)
	}
	// The writer holds MatchFound; the opening GameState is queued.
	cb.WaitStalled(t)
	queued := 1
	ids := []string{"a", "b"}
	moves := 0
	if !forfeit {
		// All moves but the last, each queueing a GameState for b.
		moves = nim.StartPile/nim.MaxTake - 1
		queued += moves
	}
	for i := 0; i < moves; i++ {
		if err := m.Act(ids[i%2], take(nim.MaxTake)); err != nil {
			t.Fatal(err)
		}
	}
	// Leave room for exactly the messages before GameOver: the last
	// GameState after a winning move, nothing after a forfeit.
	room := 0
	if !forfeit {
		room = 1
	}
	for queued < sendQueue-room {
		if err := b.Send(&pb.Envelope{}); err != nil {
			t.Fatalf("filling the queue: %v", err)
		}
		queued++
	}
	if b.Closed() {
		t.Fatal("b closed before the game ended")
	}
	if forfeit {
		m.Forfeit("a")
	} else if err := m.Act(ids[moves%2], take(nim.MaxTake)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotChecked, gotRegistered := checked, registered
	mu.Unlock()
	if !gotChecked {
		t.Fatalf("forfeit=%v: GameOver did not overflow b's queue; has its size changed from %d?", forfeit, sendQueue)
	}
	if gotRegistered {
		t.Fatalf("forfeit=%v: session still registered when GameOver was sent", forfeit)
	}
}

// The player to move forfeits when their turn runs out.
func TestTurnTimeoutForfeits(t *testing.T) {
	m := game.NewManager(nim.New)
	m.SetTurnTimeout(80 * time.Millisecond)
	p := newPair(t)
	if _, err := m.Create("s1", []*player.Player{p.a, p.b}); err != nil {
		t.Fatal(err)
	}
	if left := p.ca.WaitFor(t, playertest.IsGameState).GetGameState().GetTurnTimeLeftMs(); left != 80 {
		t.Fatalf("turn_time_left_ms = %d, want 80", left)
	}
	for _, c := range []*playertest.Conn{p.ca, p.cb} {
		over := c.WaitFor(t, playertest.IsGameOver).GetGameOver()
		if over.GetWinnerId() != "b" || over.GetReason() != game.ReasonTimeout {
			t.Fatalf("GameOver %v, want b to win on time", over)
		}
	}
	if m.Count() != 0 || p.a.Elo() >= player.DefaultElo {
		t.Fatalf("session not ended as a rated loss: count=%d elo=%d", m.Count(), p.a.Elo())
	}
}

// Each move restarts the clock, and an earlier turn's clock never ends the
// game.
func TestMoveRestartsTurnClock(t *testing.T) {
	m := game.NewManager(nim.New)
	const limit = time.Second
	m.SetTurnTimeout(limit)
	p := newPair(t)
	if _, err := m.Create("s1", []*player.Player{p.a, p.b}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	// Turn 2's clock starts inside Act, so it cannot run out before
	// moved+limit; a load-delayed timer only makes the game end later. Had
	// the move not restarted the clock, or turn 1's clock ended the game,
	// GameOver would come about 100ms before that.
	moved := time.Now()
	if err := m.Act("a", take(1)); err != nil {
		t.Fatal(err)
	}
	over := p.ca.WaitFor(t, playertest.IsGameOver).GetGameOver()
	if elapsed := time.Since(moved); elapsed < limit {
		t.Fatalf("game ended %v after the move, before turn 2's %v clock ran out", elapsed, limit)
	}
	if over.GetWinnerId() != "a" || over.GetReason() != game.ReasonTimeout {
		t.Fatalf("GameOver %v, want a to win when b runs out", over)
	}
	time.Sleep(100 * time.Millisecond)
	if gameOvers(p.ca) != 1 {
		t.Fatal("GameOver sent more than once")
	}
}

func TestNoTurnTimeout(t *testing.T) {
	m := game.NewManager(nim.New)
	m.SetTurnTimeout(0)
	p := newPair(t)
	if _, err := m.Create("s1", []*player.Player{p.a, p.b}); err != nil {
		t.Fatal(err)
	}
	if left := p.ca.WaitFor(t, playertest.IsGameState).GetGameState().GetTurnTimeLeftMs(); left != 0 {
		t.Fatalf("turn_time_left_ms = %d, want 0 with no limit", left)
	}
	time.Sleep(100 * time.Millisecond)
	if gameOvers(p.ca) != 0 || m.Count() != 1 {
		t.Fatal("game without a turn limit ended")
	}
}

// Either player may resign at any time; the opponent wins a rated game.
func TestResign(t *testing.T) {
	m := game.NewManager(nim.New)
	if err := m.Resign("a"); !errors.Is(err, game.ErrNotInGame) {
		t.Fatalf("resign outside a game: %v", err)
	}
	p := newPair(t)
	if _, err := m.Create("s1", []*player.Player{p.a, p.b}); err != nil {
		t.Fatal(err)
	}
	// b resigns on a's turn.
	if err := m.Resign("b"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*playertest.Conn{p.ca, p.cb} {
		over := c.WaitFor(t, playertest.IsGameOver).GetGameOver()
		if over.GetWinnerId() != "a" || over.GetReason() != game.ReasonResign {
			t.Fatalf("GameOver %v, want a to win by resignation", over)
		}
	}
	if m.Count() != 0 || p.a.Elo() <= player.DefaultElo {
		t.Fatal("resignation should end a rated game")
	}
	if err := m.Resign("b"); !errors.Is(err, game.ErrNotInGame) {
		t.Fatalf("resign after the game: %v", err)
	}
}

// panicGame is Nim that panics in the method named by its mode.
type panicGame struct {
	game.Game
	mode string
}

func (g *panicGame) Apply(id string, a *pb.GameAction) error {
	if g.mode == "apply" {
		panic("apply bug")
	}
	return g.Game.Apply(id, a)
}

func (g *panicGame) State() []byte {
	if g.mode == "state" {
		panic("state bug")
	}
	return g.Game.State()
}

func (g *panicGame) Result() (bool, string, string) {
	if g.mode == "result" {
		panic("result bug")
	}
	return g.Game.Result()
}

func panicFactory(mode string) game.Factory {
	return func(ids []string) game.Game {
		if mode == "factory" {
			panic("factory bug")
		}
		return &panicGame{Game: nim.New(ids), mode: mode}
	}
}

func isGameFailed(e *pb.Envelope) bool { return e.GetError().GetCode() == game.CodeGameFailed }

// A panic in the game's code ends only that session: the players get an
// error (and GameOver when the match had started), ratings stay, and the
// manager keeps working.
func TestPanickingGameEndsSession(t *testing.T) {
	for _, mode := range []string{"factory", "state", "apply", "result"} {
		t.Run(mode, func(t *testing.T) {
			m := game.NewManager(panicFactory(mode))
			p := newPair(t)
			_, err := m.Create("s1", []*player.Player{p.a, p.b})
			if mode == "factory" || mode == "state" {
				if !errors.Is(err, game.ErrGameFailed) {
					t.Fatalf("Create: %v, want ErrGameFailed", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if err := m.Act("a", take(1)); err != nil {
					t.Fatalf("Act: %v", err)
				}
			}
			for _, c := range []*playertest.Conn{p.ca, p.cb} {
				c.WaitFor(t, isGameFailed)
				if mode != "factory" {
					over := c.WaitFor(t, playertest.IsGameOver).GetGameOver()
					if over.GetWinnerId() != "" || over.GetReason() != game.ReasonGameError ||
						over.GetCause() != pb.EndCause_END_CAUSE_GAME_ERROR {
						t.Fatalf("GameOver %v, want no winner, reason %q and cause game error", over, game.ReasonGameError)
					}
				}
			}
			if m.Count() != 0 || m.GetByPlayer("a") != nil || m.GetByPlayer("b") != nil {
				t.Fatal("failed session left behind")
			}
			if p.a.Elo() != player.DefaultElo || p.b.Elo() != player.DefaultElo {
				t.Fatal("a failed game must not change ratings")
			}
			if err := m.Act("a", take(1)); !errors.Is(err, game.ErrNotInGame) {
				t.Fatalf("act after failure: %v", err)
			}
		})
	}
}

// reasonGame ends on the first move with a win for the mover and the given
// reason.
type reasonGame struct {
	reason string
	winner string
}

func (g *reasonGame) Apply(id string, _ *pb.GameAction) error { g.winner = id; return nil }
func (g *reasonGame) State() []byte                           { return nil }
func (g *reasonGame) Result() (bool, string, string)          { return g.winner != "", g.winner, g.reason }

// A game's own result may use the session's reason strings. It is still a
// normal, rated result: no CodeGameFailed, and the cause says the game
// decided it.
func TestGameReasonMatchingSessionReasonIsAResult(t *testing.T) {
	for _, reason := range []string{game.ReasonGameError, game.ReasonTimeout, game.ReasonResign, game.ReasonForfeit} {
		t.Run(reason, func(t *testing.T) {
			m := game.NewManager(func([]string) game.Game { return &reasonGame{reason: reason} })
			p := newPair(t)
			if _, err := m.Create("s1", []*player.Player{p.a, p.b}); err != nil {
				t.Fatal(err)
			}
			if err := m.Act("a", &pb.GameAction{}); err != nil {
				t.Fatal(err)
			}
			for _, c := range []*playertest.Conn{p.ca, p.cb} {
				over := c.WaitFor(t, playertest.IsGameOver).GetGameOver()
				if over.GetWinnerId() != "a" || over.GetReason() != reason || over.GetCause() != pb.EndCause_END_CAUSE_RESULT {
					t.Fatalf("GameOver %v, want a to win with the game's reason and cause result", over)
				}
			}
			time.Sleep(20 * time.Millisecond)
			if n := p.ca.Count(isGameFailed) + p.cb.Count(isGameFailed); n != 0 {
				t.Fatalf("%d CodeGameFailed errors after a normal result", n)
			}
			if p.a.Elo() <= player.DefaultElo || m.Count() != 0 {
				t.Fatalf("want a rated, ended game: elo=%d count=%d", p.a.Elo(), m.Count())
			}
		})
	}
}

// A turn's timer firing while that turn's move is applied ends the game at
// most once: either the move wins the race and the stale timer does
// nothing, or the timer wins and the move is refused.
func TestTimeoutAndMoveRaceOnSameTurn(t *testing.T) {
	for i := 0; i < 100; i++ {
		m := game.NewManager(nim.New)
		m.SetTurnTimeout(time.Hour) // the test fires the timer itself
		var hookRuns atomic.Int32
		m.OnGameOver(func(*game.Session) { hookRuns.Add(1) })
		p := newPair(t)
		s, err := m.Create("s", []*player.Player{p.a, p.b})
		if err != nil {
			t.Fatal(err)
		}
		// end runs the hooks on the goroutine that ended the game, so they
		// have run once both calls return.
		var actErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); actErr = m.Act("a", take(1)) }()
		go func() { defer wg.Done(); s.Expire(1) }()
		wg.Wait()

		if actErr == nil {
			// The move came first: turn 2 runs and the turn-1 timer was stale.
			if s.Done() || s.TurnNumber() != 2 || m.Count() != 1 || gameOvers(p.ca) != 0 || hookRuns.Load() != 0 {
				t.Fatalf("iteration %d: move won but the game ended or did not advance", i)
			}
			continue
		}
		if !errors.Is(actErr, game.ErrGameOver) && !errors.Is(actErr, game.ErrNotInGame) {
			t.Fatalf("iteration %d: move after timeout: %v", i, actErr)
		}
		over := p.ca.WaitFor(t, playertest.IsGameOver).GetGameOver()
		if over.GetWinnerId() != "b" || over.GetCause() != pb.EndCause_END_CAUSE_TIMEOUT {
			t.Fatalf("iteration %d: GameOver %v, want b to win on time", i, over)
		}
		time.Sleep(2 * time.Millisecond)
		if runs := hookRuns.Load(); gameOvers(p.ca) != 1 || gameOvers(p.cb) != 1 || runs != 1 {
			t.Fatalf("iteration %d: GameOver a=%d b=%d, hooks %d; want 1 each", i, gameOvers(p.ca), gameOvers(p.cb), runs)
		}
		if p.b.Elo() != 1016 || p.a.Elo() != 984 {
			t.Fatalf("iteration %d: ratings %d %d, want one rated timeout", i, p.a.Elo(), p.b.Elo())
		}
	}
}
