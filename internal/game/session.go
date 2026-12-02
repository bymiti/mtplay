// Package game runs turn-based sessions between matched players. The rules
// of a particular game plug in through the Game interface.
package game

import (
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/pkg/pb"
)

var (
	// ErrNotInGame means the player has no active session.
	ErrNotInGame = errors.New("not in a game session")
	// ErrNotYourTurn means another player is to move.
	ErrNotYourTurn = errors.New("not your turn")
	// ErrGameOver means the session has already finished.
	ErrGameOver = errors.New("game is over")
	// ErrAlreadyInGame means a player already has an active session.
	ErrAlreadyInGame = errors.New("player already in a game session")
	// ErrPlayerGone means a player disconnected before the session started.
	ErrPlayerGone = errors.New("player disconnected")
	// ErrGameFailed means the game's code panicked. The session it belonged
	// to has ended, or never started.
	ErrGameFailed = errors.New("game failed")
)

// GameOver reasons set by the session itself. They are display text only:
// GameOver.cause says what ended the game, so a game's own Result may use
// any of these strings without being mistaken for the session's.
const (
	// ReasonForfeit: a player left mid-game; the opponent wins.
	ReasonForfeit = "opponent disconnected"
	// ReasonResign: a player resigned; the opponent wins.
	ReasonResign = "player resigned"
	// ReasonTimeout: the player to move ran out of time; the opponent wins.
	ReasonTimeout = "turn timed out"
	// ReasonGameError: the game's code failed. Nobody wins and ratings stay.
	ReasonGameError = "game error"
)

// CodeGameFailed is the Error code players get when the game's code fails.
const CodeGameFailed int32 = 500

// DefaultTurnTimeout is how long a player has for each move unless
// SetTurnTimeout changes it.
const DefaultTurnTimeout = 60 * time.Second

// Game holds the rules and state of one match. A Session serializes every
// call, so implementations need no locking of their own. A panic in any
// method, or in the Factory, ends that session with cause
// END_CAUSE_GAME_ERROR instead of crashing the server. Result's reason is
// display text and may be any string.
type Game interface {
	// Apply validates and applies an action by playerID. It is only called
	// on that player's turn, before the game is over. A returned error
	// rejects the move and leaves the turn unchanged.
	Apply(playerID string, action *pb.GameAction) error
	// State returns the encoded state sent to clients in GameState.
	State() []byte
	// Result reports whether the game is over and who won ("" for a draw).
	Result() (over bool, winnerID, reason string)
}

// Factory creates a new Game for players listed in turn order.
type Factory func(playerIDs []string) Game

// Session is one game between matched players. Turns rotate through
// Players in order.
type Session struct {
	ID      string
	Players []*player.Player

	// turnTimeout is how long each move may take; 0 means no limit.
	turnTimeout time.Duration
	// onTimeout runs on the timer goroutine, with no lock held, when a turn
	// runs out; it gets the turn number the timer was armed for.
	onTimeout func(turn int32)

	mu         sync.Mutex
	game       Game
	turnIndex  int
	turnNumber int32
	done       bool
	// over is set once the game reports a result, so the last GameState
	// names no player to move.
	over  bool
	timer *time.Timer
}

// CurrentPlayer returns the player whose turn it is.
func (s *Session) CurrentPlayer() *player.Player {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current()
}

// TurnNumber returns the current turn, starting at 1.
func (s *Session) TurnNumber() int32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnNumber
}

// Done reports whether the session has finished.
func (s *Session) Done() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

func (s *Session) current() *player.Player {
	return s.Players[s.turnIndex%len(s.Players)]
}

// start announces the match, sends the opening state and starts the first
// turn's clock. The caller holds no session lock; start takes it so no
// action can slip in between. It returns a GameOver message when the game
// fails on its opening state.
func (s *Session) start() *pb.Envelope {
	s.mu.Lock()
	defer s.mu.Unlock()
	infos := make([]*pb.PlayerInfo, len(s.Players))
	for i, p := range s.Players {
		infos[i] = p.Info()
	}
	s.broadcast(&pb.Envelope{Payload: &pb.Envelope_MatchFound{
		MatchFound: &pb.MatchFound{SessionId: s.ID, Players: infos},
	}})
	if err := s.broadcastState(); err != nil {
		return s.fail()
	}
	s.armTimer()
	return nil
}

// armTimer starts the clock for the current turn. It must run with s.mu
// held, after the turn's GameState is sent.
func (s *Session) armTimer() {
	if s.turnTimeout <= 0 || s.over || s.done {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	turn := s.turnNumber
	s.timer = time.AfterFunc(s.turnTimeout, func() { s.onTimeout(turn) })
}

// expire ends the game when turn is still the current one: the player to
// move forfeits. It returns the GameOver message, or nil when that turn has
// already been played or the game is over.
func (s *Session) expire(turn int32) *pb.Envelope {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done || s.over || s.turnNumber != turn {
		return nil
	}
	return s.forfeitLocked(s.current().ID, pb.EndCause_END_CAUSE_TIMEOUT)
}

// apply runs one action. When the action ends the game it returns the
// GameOver message, which the caller sends once the session is removed.
func (s *Session) apply(playerID string, action *pb.GameAction) (*pb.Envelope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return nil, ErrGameOver
	}
	if s.current().ID != playerID {
		return nil, ErrNotYourTurn
	}
	var moveErr error
	if err := guard(s.ID, func() { moveErr = s.game.Apply(playerID, action) }); err != nil {
		return s.fail(), nil
	}
	if moveErr != nil {
		return nil, moveErr
	}
	s.turnIndex++
	s.turnNumber++
	var over bool
	var winner, reason string
	if err := guard(s.ID, func() { over, winner, reason = s.game.Result() }); err != nil {
		return s.fail(), nil
	}
	s.over = over
	if err := s.broadcastState(); err != nil {
		return s.fail(), nil
	}

	if over {
		return s.finish(winner, reason, pb.EndCause_END_CAUSE_RESULT), nil
	}
	s.armTimer()
	return nil, nil
}

// forfeit ends the game because playerID left or resigned, for cause. The
// remaining player wins when exactly one is left. It returns the GameOver
// message to send, or nil when the game had already ended.
func (s *Session) forfeit(playerID string, cause pb.EndCause) *pb.Envelope {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return nil
	}
	return s.forfeitLocked(playerID, cause)
}

func (s *Session) forfeitLocked(playerID string, cause pb.EndCause) *pb.Envelope {
	winner := ""
	remaining := 0
	for _, p := range s.Players {
		if p.ID != playerID {
			winner = p.ID
			remaining++
		}
	}
	if remaining != 1 {
		winner = ""
	}
	return s.finish(winner, sessionReasons[cause], cause)
}

// fail ends the game after its code panicked: no winner, no rating change.
// It must run with s.mu held.
func (s *Session) fail() *pb.Envelope {
	return s.finish("", ReasonGameError, pb.EndCause_END_CAUSE_GAME_ERROR)
}

// sessionReasons is the GameOver reason the session sets for each cause it
// decides itself.
var sessionReasons = map[pb.EndCause]string{
	pb.EndCause_END_CAUSE_FORFEIT:    ReasonForfeit,
	pb.EndCause_END_CAUSE_RESIGN:     ReasonResign,
	pb.EndCause_END_CAUSE_TIMEOUT:    ReasonTimeout,
	pb.EndCause_END_CAUSE_GAME_ERROR: ReasonGameError,
}

// finish marks the session done, stops the turn clock, updates ratings
// unless the game failed and returns the GameOver message. It must run with s.mu held and
// only once. The message is sent after the session is removed, so a client
// that re-queues on GameOver is never refused as still in a game. No other
// message can follow it: once done, the session sends nothing more.
func (s *Session) finish(winnerID, reason string, cause pb.EndCause) *pb.Envelope {
	s.done = true
	s.over = true
	if s.timer != nil {
		s.timer.Stop()
	}
	if cause != pb.EndCause_END_CAUSE_GAME_ERROR {
		updateRatings(s.Players, winnerID)
	}
	scores := make(map[string]int32, len(s.Players))
	for _, p := range s.Players {
		scores[p.ID] = p.Elo()
	}
	return &pb.Envelope{Payload: &pb.Envelope_GameOver{
		GameOver: &pb.GameOver{SessionId: s.ID, WinnerId: winnerID, Reason: reason, Scores: scores, Cause: cause},
	}}
}

// broadcastState sends the current state. It must run with s.mu held, which
// keeps GameState messages in turn order for every receiver. Once the game
// has a result, CurrentTurn is empty: nobody may move. It sends nothing and
// returns ErrGameFailed when the game's State panics.
func (s *Session) broadcastState() error {
	var state []byte
	if err := guard(s.ID, func() { state = s.game.State() }); err != nil {
		return err
	}
	turn := ""
	var timeLeft int32
	if !s.over {
		turn = s.current().ID
		timeLeft = int32(s.turnTimeout.Milliseconds())
	}
	s.broadcast(&pb.Envelope{Payload: &pb.Envelope_GameState{
		GameState: &pb.GameState{
			SessionId:      s.ID,
			State:          state,
			CurrentTurn:    turn,
			TurnNumber:     s.turnNumber,
			TurnTimeLeftMs: timeLeft,
		},
	}})
	return nil
}

// guard runs a call into the game's code and turns a panic into
// ErrGameFailed, logging it with its stack.
func guard(sessionID string, call func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("game panic in session %s: %v\n%s", sessionID, r, debug.Stack())
			err = fmt.Errorf("%w: %v", ErrGameFailed, r)
		}
	}()
	call()
	return nil
}

// broadcast sends env to every player. Players is fixed at creation, so it
// needs no lock.
func (s *Session) broadcast(env *pb.Envelope) {
	for _, p := range s.Players {
		_ = p.Send(env)
	}
}

// Manager tracks active sessions. Lock order: Manager, then Session, then
// Player; a Session lock is never held while taking the Manager lock.
type Manager struct {
	newGame Factory

	mu            sync.Mutex
	turnTimeout   time.Duration
	sessions      map[string]*Session
	playerSession map[string]*Session
	onGameOver    []func(*Session)
}

// OnGameOver adds a function called after each session ends, once its
// GameOver is sent and ratings are updated, with no lock held. Functions
// run in the order they were added; adding one never replaces another. A
// panic in one is logged and the others still run.
func (m *Manager) OnGameOver(fn func(*Session)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onGameOver = append(m.onGameOver, fn)
}

// NewManager creates a session manager that builds games with newGame.
// Turns time out after DefaultTurnTimeout.
func NewManager(newGame Factory) *Manager {
	return &Manager{
		newGame:       newGame,
		turnTimeout:   DefaultTurnTimeout,
		sessions:      make(map[string]*Session),
		playerSession: make(map[string]*Session),
	}
}

// SetTurnTimeout changes how long a player has for each move in sessions
// created afterwards; when it runs out, that player forfeits with
// ReasonTimeout. Zero or less means no limit.
func (m *Manager) SetTurnTimeout(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turnTimeout = max(d, 0)
}

// Create starts a session: it sends MatchFound and the opening GameState to
// every player. It fails without side effects if a player has disconnected
// or is already in a session. If the game's code panics while the session
// is set up, the players get Error CodeGameFailed (and GameOver with
// cause END_CAUSE_GAME_ERROR once MatchFound was sent), and Create returns
// ErrGameFailed with no session left behind.
func (m *Manager) Create(id string, players []*player.Player) (*Session, error) {
	s, over, err := m.create(id, players)
	switch {
	case over != nil:
		m.notifyFailed(s, over)
		return nil, err
	case errors.Is(err, ErrGameFailed):
		for _, p := range players {
			_ = p.SendError(CodeGameFailed, "the game failed to start")
		}
	}
	return s, err
}

// create registers and starts a session under m.mu. When the game fails
// after MatchFound went out, it returns the removed session and its
// GameOver, which the caller sends once the lock is released.
func (m *Manager) create(id string, players []*player.Player) (*Session, *pb.Envelope, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, len(players))
	for i, p := range players {
		if p.Closed() {
			return nil, nil, ErrPlayerGone
		}
		if _, ok := m.playerSession[p.ID]; ok {
			return nil, nil, ErrAlreadyInGame
		}
		ids[i] = p.ID
	}
	var g Game
	if err := guard(id, func() { g = m.newGame(ids) }); err != nil {
		return nil, nil, err
	}
	if g == nil {
		log.Printf("game factory returned nil for session %s", id)
		return nil, nil, ErrGameFailed
	}
	s := &Session{ID: id, Players: players, game: g, turnNumber: 1, turnTimeout: m.turnTimeout}
	s.onTimeout = func(turn int32) {
		if over := s.expire(turn); over != nil {
			m.end(s, over)
		}
	}
	m.sessions[id] = s
	for _, p := range players {
		m.playerSession[p.ID] = s
	}
	// Still under m.mu, so no action can reach the session before the
	// players have MatchFound and the opening state.
	if over := s.start(); over != nil {
		m.removeLocked(s)
		return s, over, ErrGameFailed
	}
	return s, nil, nil
}

// GetByPlayer returns the player's active session, or nil.
func (m *Manager) GetByPlayer(playerID string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.playerSession[playerID]
}

// Count returns the number of active sessions.
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// Act applies a player's action in their session and removes the session
// when the action ends the game.
func (m *Manager) Act(playerID string, action *pb.GameAction) error {
	s := m.GetByPlayer(playerID)
	if s == nil {
		return ErrNotInGame
	}
	over, err := s.apply(playerID, action)
	if over != nil {
		m.end(s, over)
	}
	return err
}

// Forfeit ends the player's session, if any, in favour of the opponent.
// Call it when a player disconnects.
func (m *Manager) Forfeit(playerID string) {
	s := m.GetByPlayer(playerID)
	if s == nil {
		return
	}
	if over := s.forfeit(playerID, pb.EndCause_END_CAUSE_FORFEIT); over != nil {
		m.end(s, over)
	}
}

// Resign ends the player's session in favour of the opponent, on any turn.
func (m *Manager) Resign(playerID string) error {
	s := m.GetByPlayer(playerID)
	if s == nil {
		return ErrNotInGame
	}
	over := s.forfeit(playerID, pb.EndCause_END_CAUSE_RESIGN)
	if over == nil {
		return ErrGameOver
	}
	m.end(s, over)
	return nil
}

// end removes a finished session, sends its GameOver and runs the
// OnGameOver hooks. A session whose game failed (cause
// END_CAUSE_GAME_ERROR, never inferred from the reason text) also sends
// each player Error CodeGameFailed after the GameOver.
func (m *Manager) end(s *Session, over *pb.Envelope) {
	hooks := m.remove(s)
	if over.GetGameOver().GetCause() == pb.EndCause_END_CAUSE_GAME_ERROR {
		m.notifyFailed(s, over)
	} else {
		s.broadcast(over)
	}
	for _, fn := range hooks {
		runHook(s, fn)
	}
}

// runHook calls one OnGameOver hook. A panic in it is logged with its stack
// and swallowed, so it neither crashes the server (the turn timer calls end
// on its own goroutine) nor stops the hooks after it.
func runHook(s *Session, fn func(*Session)) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("OnGameOver hook panic in session %s: %v\n%s", s.ID, r, debug.Stack())
		}
	}()
	fn(s)
}

// notifyFailed sends a failed session's GameOver, then an Error saying why.
func (m *Manager) notifyFailed(s *Session, over *pb.Envelope) {
	s.broadcast(over)
	for _, p := range s.Players {
		_ = p.SendError(CodeGameFailed, "the game failed and was ended")
	}
}

// remove drops a finished session and only the player mappings that still
// point at it. It returns the OnGameOver hooks to run.
func (m *Manager) remove(s *Session) []func(*Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removeLocked(s)
	return m.onGameOver
}

func (m *Manager) removeLocked(s *Session) {
	if m.sessions[s.ID] == s {
		delete(m.sessions, s.ID)
	}
	for _, p := range s.Players {
		if m.playerSession[p.ID] == s {
			delete(m.playerSession, p.ID)
		}
	}
}
