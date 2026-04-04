package game

import (
	"sync"

	"github.com/tiennm99/260404/internal/player"
	"github.com/tiennm99/260404/pkg/pb"
)

// Session represents an active game between matched players.
type Session struct {
	ID         string
	Players    []*player.Player
	TurnIndex  int
	TurnNumber int32
	State      []byte // opaque game state, extensible per game type
	Done       bool

	mu sync.Mutex
}

// NewSession creates a game session from matched players.
func NewSession(id string, players []*player.Player) *Session {
	return &Session{
		ID:         id,
		Players:    players,
		TurnNumber: 1,
	}
}

// CurrentPlayer returns the player whose turn it is.
func (s *Session) CurrentPlayer() *player.Player {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Players[s.TurnIndex%len(s.Players)]
}

// ApplyAction processes a game action and advances the turn.
// Returns true if the action was accepted.
func (s *Session) ApplyAction(playerID string, action *pb.GameAction) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.Done {
		return false
	}

	current := s.Players[s.TurnIndex%len(s.Players)]
	if current.ID != playerID {
		return false
	}

	// Store action data as new state (game-specific logic extends here).
	s.State = action.Data
	s.TurnIndex++
	s.TurnNumber++

	return true
}

// BroadcastState sends the current game state to all session players.
func (s *Session) BroadcastState() {
	s.mu.Lock()
	current := s.Players[s.TurnIndex%len(s.Players)]
	msg := &pb.Envelope{
		Payload: &pb.Envelope_GameState{
			GameState: &pb.GameState{
				SessionId:  s.ID,
				State:      s.State,
				CurrentTurn: current.ID,
				TurnNumber: s.TurnNumber,
			},
		},
	}
	players := make([]*player.Player, len(s.Players))
	copy(players, s.Players)
	s.mu.Unlock()

	for _, p := range players {
		_ = p.Send(msg)
	}
}

// End marks the session as done and broadcasts the result.
func (s *Session) End(winnerID, reason string, scores map[string]int32) {
	s.mu.Lock()
	s.Done = true
	players := make([]*player.Player, len(s.Players))
	copy(players, s.Players)
	s.mu.Unlock()

	msg := &pb.Envelope{
		Payload: &pb.Envelope_GameOver{
			GameOver: &pb.GameOver{
				SessionId: s.ID,
				WinnerId:  winnerID,
				Reason:    reason,
				Scores:    scores,
			},
		},
	}
	for _, p := range players {
		_ = p.Send(msg)
	}
}

// Manager tracks all active game sessions.
type Manager struct {
	sessions map[string]*Session
	// playerSession maps player ID -> session ID for routing game actions.
	playerSession map[string]string
	mu            sync.RWMutex
}

// NewManager creates a game session manager.
func NewManager() *Manager {
	return &Manager{
		sessions:      make(map[string]*Session),
		playerSession: make(map[string]string),
	}
}

// Create registers a new game session.
func (m *Manager) Create(id string, players []*player.Player) *Session {
	s := NewSession(id, players)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[id] = s
	for _, p := range players {
		m.playerSession[p.ID] = id
	}
	return s
}

// GetByPlayer returns the session a player is in.
func (m *Manager) GetByPlayer(playerID string) *Session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sid, ok := m.playerSession[playerID]
	if !ok {
		return nil
	}
	return m.sessions[sid]
}

// Remove cleans up a finished session.
func (m *Manager) Remove(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[id]; ok {
		for _, p := range s.Players {
			delete(m.playerSession, p.ID)
		}
		delete(m.sessions, id)
	}
}
