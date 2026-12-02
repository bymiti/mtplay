// Package player models a connected client and its outbound message queue.
package player

import (
	"errors"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tiennm99dev/mtplay/pkg/pb"
	"google.golang.org/protobuf/proto"
)

const (
	// DefaultElo is the rating every new player starts with.
	DefaultElo int32 = 1000

	// sendBuffer is how many outbound messages may wait for one player.
	// A client that falls this far behind is disconnected instead of
	// stalling the goroutine that is sending to it.
	sendBuffer = 64
	// writeWait bounds a single socket write.
	writeWait = 10 * time.Second
	// DefaultPingPeriod is how often the server pings the client. The read
	// side must use a read deadline longer than this.
	DefaultPingPeriod = 30 * time.Second
)

var (
	// ErrClosed is returned by Send after the player has been closed.
	ErrClosed = errors.New("player connection closed")
	// ErrSlowConsumer is returned by Send when the outbound queue is full;
	// the player is closed when this happens.
	ErrSlowConsumer = errors.New("player outbound queue full")
)

// Conn is the part of a WebSocket connection the player writes to.
// *websocket.Conn satisfies it.
type Conn interface {
	WriteMessage(messageType int, data []byte) error
	SetWriteDeadline(t time.Time) error
	Close() error
}

// Player represents a connected client.
//
// Send never blocks: messages go into a bounded queue drained by a single
// writer goroutine, so callers may send while holding their own locks, and
// messages reach the client in the order Send was called.
type Player struct {
	ID string

	conn      Conn
	send      chan []byte
	done      chan struct{}
	closeOnce sync.Once

	mu     sync.Mutex
	name   string
	elo    int32
	roomID string
}

// New creates a player that pings every DefaultPingPeriod and starts its
// writer goroutine. Call Close when the connection ends.
func New(id, name string, elo int32, conn Conn) *Player {
	return NewWithPing(id, name, elo, conn, DefaultPingPeriod)
}

// NewWithPing is New with a custom ping period.
func NewWithPing(id, name string, elo int32, conn Conn, pingPeriod time.Duration) *Player {
	p := &Player{
		ID:   id,
		conn: conn,
		send: make(chan []byte, sendBuffer),
		done: make(chan struct{}),
		name: name,
		elo:  elo,
	}
	go p.writeLoop(pingPeriod)
	return p
}

func (p *Player) writeLoop(pingPeriod time.Duration) {
	ping := time.NewTicker(pingPeriod)
	defer ping.Stop()
	for {
		select {
		case <-p.done:
			return
		case data := <-p.send:
			if err := p.write(websocket.BinaryMessage, data); err != nil {
				p.Close()
				return
			}
		case <-ping.C:
			if err := p.write(websocket.PingMessage, nil); err != nil {
				p.Close()
				return
			}
		}
	}
}

func (p *Player) write(messageType int, data []byte) error {
	if err := p.conn.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
		return err
	}
	return p.conn.WriteMessage(messageType, data)
}

// Send queues a protobuf envelope for the client. It never blocks. If the
// queue is full the player is closed and ErrSlowConsumer is returned.
func (p *Player) Send(env *pb.Envelope) error {
	data, err := proto.Marshal(env)
	if err != nil {
		return err
	}
	select {
	case <-p.done:
		return ErrClosed
	default:
	}
	select {
	case p.send <- data:
		return nil
	case <-p.done:
		return ErrClosed
	default:
		p.Close()
		return ErrSlowConsumer
	}
}

// SendError sends an error envelope to the player.
func (p *Player) SendError(code int32, msg string) error {
	return p.Send(&pb.Envelope{
		Payload: &pb.Envelope_Error{
			Error: &pb.Error{Code: code, Message: msg},
		},
	})
}

// Close stops the writer and closes the connection. Closing the connection
// also ends the reader, which runs the normal disconnect cleanup. Safe to
// call more than once and from any goroutine.
func (p *Player) Close() {
	p.closeOnce.Do(func() {
		close(p.done)
		_ = p.conn.Close()
	})
}

// Closed reports whether Close has been called.
func (p *Player) Closed() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// Done is closed when the player is closed.
func (p *Player) Done() <-chan struct{} { return p.done }

// Name returns the display name.
func (p *Player) Name() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.name
}

// SetName changes the display name.
func (p *Player) SetName(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.name = name
}

// Elo returns the server-side rating.
func (p *Player) Elo() int32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.elo
}

// SetElo changes the server-side rating.
func (p *Player) SetElo(elo int32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.elo = elo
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
	p.mu.Lock()
	defer p.mu.Unlock()
	return &pb.PlayerInfo{Id: p.ID, Name: p.name, Elo: p.elo}
}
