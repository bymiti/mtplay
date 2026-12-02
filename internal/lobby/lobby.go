// Package lobby keeps chat rooms where players gather before a match.
package lobby

import (
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/pkg/pb"
)

// DefaultRoom is used when a join names no room.
const DefaultRoom = "default"

// ErrNotInRoom means the player has not joined a room.
var ErrNotInRoom = errors.New("not in a lobby room")

// Room is a lobby room where players gather and chat.
type Room struct {
	ID      string
	players map[string]*player.Player
}

// Manager manages all lobby rooms. One mutex guards rooms and membership,
// so a room is only deleted when it is truly empty and no join can land in
// a room that has been dropped. Sends happen under the lock; Player.Send
// never blocks.
type Manager struct {
	mu    sync.Mutex
	rooms map[string]*Room
}

// NewManager creates a lobby manager.
func NewManager() *Manager {
	return &Manager{rooms: make(map[string]*Room)}
}

// Join moves a player into a room, leaving any room they were in first.
// An empty roomID means DefaultRoom. The joiner gets LobbyState and the
// other members get PlayerJoined.
func (m *Manager) Join(p *player.Player, roomID string) {
	if roomID == "" {
		roomID = DefaultRoom
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	m.leaveLocked(p)

	room, ok := m.rooms[roomID]
	if !ok {
		room = &Room{ID: roomID, players: make(map[string]*player.Player)}
		m.rooms[roomID] = room
	}
	room.players[p.ID] = p
	p.SetRoomID(roomID)

	_ = p.Send(&pb.Envelope{Payload: &pb.Envelope_LobbyState{
		LobbyState: &pb.LobbyState{RoomId: roomID, Players: room.infos()},
	}})
	room.sendExcept(p.ID, &pb.Envelope{Payload: &pb.Envelope_PlayerJoined{
		PlayerJoined: &pb.PlayerJoined{Player: p.Info()},
	}})
}

// Leave removes a player from their current room, if any.
func (m *Manager) Leave(p *player.Player) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.leaveLocked(p)
}

func (m *Manager) leaveLocked(p *player.Player) {
	roomID := p.RoomID()
	if roomID == "" {
		return
	}
	p.SetRoomID("")
	room, ok := m.rooms[roomID]
	if !ok {
		return
	}
	delete(room.players, p.ID)
	if len(room.players) == 0 {
		delete(m.rooms, roomID)
		return
	}
	room.sendExcept(p.ID, &pb.Envelope{Payload: &pb.Envelope_PlayerLeft{
		PlayerLeft: &pb.PlayerLeft{PlayerId: p.ID},
	}})
}

// Update sends a player's current info (name and rating) to everyone in
// their room, that player included, as PlayerUpdated. It does nothing when
// the player is in no room.
func (m *Manager) Update(p *player.Player) {
	m.mu.Lock()
	defer m.mu.Unlock()
	room, ok := m.rooms[p.RoomID()]
	if !ok {
		return
	}
	room.sendExcept("", &pb.Envelope{Payload: &pb.Envelope_PlayerUpdated{
		PlayerUpdated: &pb.PlayerUpdated{Player: p.Info()},
	}})
}

// Broadcast sends a chat message to everyone in the sender's room,
// including the sender. It returns ErrNotInRoom when the sender has no room.
func (m *Manager) Broadcast(sender *player.Player, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	room, ok := m.rooms[sender.RoomID()]
	if !ok {
		return ErrNotInRoom
	}
	room.sendExcept("", &pb.Envelope{Payload: &pb.Envelope_ChatBroadcast{
		ChatBroadcast: &pb.ChatBroadcast{
			PlayerId:   sender.ID,
			PlayerName: sender.Name(),
			Text:       text,
			Timestamp:  time.Now().UnixMilli(),
		},
	}})
	return nil
}

// Members returns the IDs of the players in a room, sorted.
func (m *Manager) Members(roomID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	room, ok := m.rooms[roomID]
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(room.players))
	for id := range room.players {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// RoomCount returns the number of rooms with at least one player.
func (m *Manager) RoomCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.rooms)
}

func (r *Room) infos() []*pb.PlayerInfo {
	infos := make([]*pb.PlayerInfo, 0, len(r.players))
	for _, p := range r.players {
		infos = append(infos, p.Info())
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Id < infos[j].Id })
	return infos
}

func (r *Room) sendExcept(skipID string, env *pb.Envelope) {
	for id, p := range r.players {
		if id != skipID {
			_ = p.Send(env)
		}
	}
}
