package lobby

import (
	"sync"
	"time"

	"github.com/tiennm99/260404/internal/player"
	"github.com/tiennm99/260404/pkg/pb"
)

// Room is a lobby room where players gather and chat.
type Room struct {
	ID      string
	players map[string]*player.Player
	mu      sync.RWMutex
}

// Manager manages all lobby rooms.
type Manager struct {
	rooms map[string]*Room
	mu    sync.RWMutex
}

// NewManager creates a lobby manager.
func NewManager() *Manager {
	return &Manager{rooms: make(map[string]*Room)}
}

// getOrCreateRoom returns an existing room or creates one.
func (m *Manager) getOrCreateRoom(id string) *Room {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.rooms[id]; ok {
		return r
	}
	r := &Room{ID: id, players: make(map[string]*player.Player)}
	m.rooms[id] = r
	return r
}

// Join adds a player to a lobby room and broadcasts the join event.
func (m *Manager) Join(p *player.Player, roomID string) {
	room := m.getOrCreateRoom(roomID)
	room.mu.Lock()
	defer room.mu.Unlock()

	room.players[p.ID] = p
	p.SetRoomID(roomID)

	// Send current lobby state to the joining player.
	players := make([]*pb.PlayerInfo, 0, len(room.players))
	for _, rp := range room.players {
		players = append(players, rp.Info())
	}
	_ = p.Send(&pb.Envelope{
		Payload: &pb.Envelope_LobbyState{
			LobbyState: &pb.LobbyState{RoomId: roomID, Players: players},
		},
	})

	// Broadcast join to others.
	joinMsg := &pb.Envelope{
		Payload: &pb.Envelope_PlayerJoined{
			PlayerJoined: &pb.PlayerJoined{Player: p.Info()},
		},
	}
	for id, rp := range room.players {
		if id != p.ID {
			_ = rp.Send(joinMsg)
		}
	}
}

// Leave removes a player from their current room.
func (m *Manager) Leave(p *player.Player) {
	roomID := p.RoomID()
	if roomID == "" {
		return
	}

	m.mu.RLock()
	room, ok := m.rooms[roomID]
	m.mu.RUnlock()
	if !ok {
		return
	}

	room.mu.Lock()
	delete(room.players, p.ID)
	empty := len(room.players) == 0
	remaining := make(map[string]*player.Player, len(room.players))
	for k, v := range room.players {
		remaining[k] = v
	}
	room.mu.Unlock()

	p.SetRoomID("")

	// Remove empty rooms.
	if empty {
		m.mu.Lock()
		delete(m.rooms, roomID)
		m.mu.Unlock()
		return
	}

	// Broadcast leave.
	leaveMsg := &pb.Envelope{
		Payload: &pb.Envelope_PlayerLeft{
			PlayerLeft: &pb.PlayerLeft{PlayerId: p.ID},
		},
	}
	for _, rp := range remaining {
		_ = rp.Send(leaveMsg)
	}
}

// Broadcast sends a chat message to all players in the sender's room.
func (m *Manager) Broadcast(sender *player.Player, text string) {
	roomID := sender.RoomID()
	if roomID == "" {
		return
	}

	m.mu.RLock()
	room, ok := m.rooms[roomID]
	m.mu.RUnlock()
	if !ok {
		return
	}

	msg := &pb.Envelope{
		Payload: &pb.Envelope_ChatBroadcast{
			ChatBroadcast: &pb.ChatBroadcast{
				PlayerId:   sender.ID,
				PlayerName: sender.Name,
				Text:       text,
				Timestamp:  time.Now().UnixMilli(),
			},
		},
	}

	room.mu.RLock()
	defer room.mu.RUnlock()
	for _, rp := range room.players {
		_ = rp.Send(msg)
	}
}
