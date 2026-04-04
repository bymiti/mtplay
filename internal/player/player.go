package player

import (
	"sync"

	"github.com/gorilla/websocket"
	"github.com/tiennm99/260404/pkg/pb"
	"google.golang.org/protobuf/proto"
)

// Player represents a connected client.
type Player struct {
	ID   string
	Name string
	Elo  int32
	Conn *websocket.Conn

	mu     sync.Mutex
	roomID string
}

// New creates a player with a WebSocket connection.
func New(id, name string, elo int32, conn *websocket.Conn) *Player {
	return &Player{
		ID:   id,
		Name: name,
		Elo:  elo,
		Conn: conn,
	}
}

// Send marshals a protobuf envelope and writes it to the WebSocket.
func (p *Player) Send(env *pb.Envelope) error {
	data, err := proto.Marshal(env)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Conn.WriteMessage(websocket.BinaryMessage, data)
}

// SendError sends an error envelope to the player.
func (p *Player) SendError(code int32, msg string) error {
	return p.Send(&pb.Envelope{
		Payload: &pb.Envelope_Error{
			Error: &pb.Error{Code: code, Message: msg},
		},
	})
}

// RoomID returns the player's current lobby room.
func (p *Player) RoomID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.roomID
}

// SetRoomID sets the player's current lobby room.
func (p *Player) SetRoomID(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.roomID = id
}

// Info returns a protobuf PlayerInfo for this player.
func (p *Player) Info() *pb.PlayerInfo {
	return &pb.PlayerInfo{
		Id:   p.ID,
		Name: p.Name,
		Elo:  p.Elo,
	}
}
