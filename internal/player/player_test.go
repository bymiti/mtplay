package player_test

import (
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/internal/player/playertest"
	"github.com/tiennm99dev/mtplay/pkg/pb"
)

func chat(text string) *pb.Envelope {
	return &pb.Envelope{Payload: &pb.Envelope_ChatBroadcast{ChatBroadcast: &pb.ChatBroadcast{Text: text}}}
}

func TestSendDeliversInOrder(t *testing.T) {
	p, conn := playertest.NewPlayer(t, "1", "alice")
	const n = 50
	for i := 0; i < n; i++ {
		if err := p.Send(chat(strconv.Itoa(i))); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}
	conn.WaitFor(t, func(e *pb.Envelope) bool { return e.GetChatBroadcast().GetText() == strconv.Itoa(n-1) })
	for i, m := range conn.Messages() {
		if got := m.GetChatBroadcast().GetText(); got != strconv.Itoa(i) {
			t.Fatalf("message %d out of order: %q", i, got)
		}
	}
}

// A client that stops reading must not block senders; it is disconnected.
func TestSlowConsumerIsClosedWithoutBlocking(t *testing.T) {
	conn := playertest.NewConn()
	conn.Stall = true
	p := player.New("1", "slow", player.DefaultElo, conn)
	t.Cleanup(p.Close)

	done := make(chan error, 1)
	go func() {
		var err error
		for i := 0; i < 1000 && err == nil; i++ {
			err = p.Send(chat("x"))
		}
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, player.ErrSlowConsumer) && !errors.Is(err, player.ErrClosed) {
			t.Fatalf("expected slow-consumer close, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Send blocked on a stalled client")
	}
	if !p.Closed() || !conn.Closed() {
		t.Fatal("stalled player should be closed")
	}
}

func TestWriteErrorClosesPlayer(t *testing.T) {
	p, conn := playertest.NewPlayer(t, "1", "alice")
	_ = conn.Close()
	_ = p.Send(chat("x"))
	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("player not closed after write error")
	}
	if err := p.Send(chat("y")); !errors.Is(err, player.ErrClosed) {
		t.Fatalf("send after close: got %v", err)
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	p, conn := playertest.NewPlayer(t, "1", "alice")
	p.Close()
	p.Close()
	if !p.Closed() || !conn.Closed() {
		t.Fatal("expected closed player and conn")
	}
}

func TestAccessorsAndInfo(t *testing.T) {
	p, conn := playertest.NewPlayer(t, "7", "alice")
	p.SetName("bob")
	p.SetElo(1234)
	p.SetRoomID("r")
	info := p.Info()
	if info.GetId() != "7" || info.GetName() != "bob" || info.GetElo() != 1234 {
		t.Fatalf("unexpected info %v", info)
	}
	if p.Name() != "bob" || p.Elo() != 1234 || p.RoomID() != "r" {
		t.Fatal("accessors disagree with setters")
	}
	if err := p.SendError(400, "bad"); err != nil {
		t.Fatal(err)
	}
	e := conn.WaitFor(t, playertest.IsError)
	if e.GetError().GetCode() != 400 || e.GetError().GetMessage() != "bad" {
		t.Fatalf("unexpected error envelope %v", e)
	}
}

// Name and Elo are written by the player's goroutine and read by others;
// run under -race this fails if the fields are not synchronized.
func TestConcurrentFieldAccess(t *testing.T) {
	p, _ := playertest.NewPlayer(t, "1", "alice")
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				p.SetName("n" + strconv.Itoa(j))
				p.SetElo(int32(i*1000 + j))
			}
		}(i)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = p.Info()
				_ = p.Name()
				_ = p.Elo()
			}
		}()
	}
	wg.Wait()
}
