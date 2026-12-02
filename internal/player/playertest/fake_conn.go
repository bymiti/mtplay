// Package playertest provides an in-memory player connection for tests.
package playertest

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/pkg/pb"
	"google.golang.org/protobuf/proto"
)

// ErrConnClosed is returned by writes after Close.
var ErrConnClosed = errors.New("fake conn closed")

// Conn records every binary message written to it. Set Stall before use to
// make writes block until Close, like a client that stopped reading. Set
// OnClose before use to run it, on the closing goroutine, at the first Close.
type Conn struct {
	Stall   bool
	OnClose func()

	mu          sync.Mutex
	msgs        []*pb.Envelope
	closed      bool
	notify      chan struct{}
	closeCh     chan struct{}
	stalled     chan struct{}
	stalledOnce sync.Once
}

// NewConn returns an empty recording connection.
func NewConn() *Conn {
	return &Conn{
		notify:  make(chan struct{}, 1),
		closeCh: make(chan struct{}),
		stalled: make(chan struct{}),
	}
}

// WaitStalled waits until a write is blocked by Stall.
func (c *Conn) WaitStalled(t testing.TB) {
	t.Helper()
	select {
	case <-c.stalled:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a stalled write")
	}
}

// WriteMessage records binary messages and ignores control frames.
func (c *Conn) WriteMessage(messageType int, data []byte) error {
	c.mu.Lock()
	stall, closed := c.Stall, c.closed
	c.mu.Unlock()
	if closed {
		return ErrConnClosed
	}
	if stall {
		c.stalledOnce.Do(func() { close(c.stalled) })
		<-c.closeCh
		return ErrConnClosed
	}
	if messageType != websocket.BinaryMessage {
		return nil
	}
	env := &pb.Envelope{}
	if err := proto.Unmarshal(data, env); err != nil {
		return err
	}
	c.mu.Lock()
	c.msgs = append(c.msgs, env)
	c.mu.Unlock()
	select {
	case c.notify <- struct{}{}:
	default:
	}
	return nil
}

// SetWriteDeadline is a no-op.
func (c *Conn) SetWriteDeadline(time.Time) error { return nil }

// Close marks the connection closed and releases stalled writes.
func (c *Conn) Close() error {
	c.mu.Lock()
	first := !c.closed
	if first {
		c.closed = true
		close(c.closeCh)
	}
	c.mu.Unlock()
	if first && c.OnClose != nil {
		c.OnClose()
	}
	return nil
}

// Closed reports whether Close was called.
func (c *Conn) Closed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// Messages returns a copy of the messages written so far.
func (c *Conn) Messages() []*pb.Envelope {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*pb.Envelope, len(c.msgs))
	copy(out, c.msgs)
	return out
}

// WaitFor waits until a written message satisfies match and returns it.
func (c *Conn) WaitFor(t testing.TB, match func(*pb.Envelope) bool) *pb.Envelope {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		for _, m := range c.Messages() {
			if match(m) {
				return m
			}
		}
		select {
		case <-c.notify:
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for message; got %v", c.Messages())
			return nil
		}
	}
}

// Count returns how many written messages satisfy match.
func (c *Conn) Count(match func(*pb.Envelope) bool) int {
	n := 0
	for _, m := range c.Messages() {
		if match(m) {
			n++
		}
	}
	return n
}

// NewPlayer creates a player backed by a recording connection and closes it
// when the test ends.
func NewPlayer(t testing.TB, id, name string) (*player.Player, *Conn) {
	t.Helper()
	c := NewConn()
	p := player.New(id, name, player.DefaultElo, c)
	t.Cleanup(p.Close)
	return p, c
}

// Is* helpers match envelope payload types.
func IsLobbyState(e *pb.Envelope) bool    { return e.GetLobbyState() != nil }
func IsPlayerJoined(e *pb.Envelope) bool  { return e.GetPlayerJoined() != nil }
func IsPlayerLeft(e *pb.Envelope) bool    { return e.GetPlayerLeft() != nil }
func IsPlayerUpdated(e *pb.Envelope) bool { return e.GetPlayerUpdated() != nil }
func IsChat(e *pb.Envelope) bool          { return e.GetChatBroadcast() != nil }
func IsMatchFound(e *pb.Envelope) bool    { return e.GetMatchFound() != nil }
func IsGameState(e *pb.Envelope) bool     { return e.GetGameState() != nil }
func IsGameOver(e *pb.Envelope) bool      { return e.GetGameOver() != nil }
func IsError(e *pb.Envelope) bool         { return e.GetError() != nil }
