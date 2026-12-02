package lobby_test

import (
	"errors"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/tiennm99dev/mtplay/internal/lobby"
	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/internal/player/playertest"
)

func TestJoinSendsStateAndAnnounces(t *testing.T) {
	m := lobby.NewManager()
	a, ca := playertest.NewPlayer(t, "1", "alice")
	b, cb := playertest.NewPlayer(t, "2", "bob")

	m.Join(a, "r")
	m.Join(b, "r")

	st := cb.WaitFor(t, playertest.IsLobbyState).GetLobbyState()
	if st.GetRoomId() != "r" || len(st.GetPlayers()) != 2 {
		t.Fatalf("unexpected lobby state %v", st)
	}
	joined := ca.WaitFor(t, playertest.IsPlayerJoined).GetPlayerJoined()
	if joined.GetPlayer().GetId() != "2" || joined.GetPlayer().GetName() != "bob" {
		t.Fatalf("unexpected join %v", joined)
	}
	if got := m.Members("r"); !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Fatalf("members = %v", got)
	}
}

func TestUpdateSendsNewInfoToWholeRoom(t *testing.T) {
	m := lobby.NewManager()
	a, ca := playertest.NewPlayer(t, "1", "alice")
	b, cb := playertest.NewPlayer(t, "2", "bob")
	c, cc := playertest.NewPlayer(t, "3", "carol")
	m.Join(a, "r")
	m.Join(b, "r")
	m.Join(c, "other")

	a.SetElo(1016)
	m.Update(a)
	for _, conn := range []*playertest.Conn{ca, cb} {
		got := conn.WaitFor(t, playertest.IsPlayerUpdated).GetPlayerUpdated().GetPlayer()
		if got.GetId() != "1" || got.GetElo() != 1016 {
			t.Fatalf("unexpected update %v", got)
		}
	}
	if cc.Count(playertest.IsPlayerUpdated) != 0 {
		t.Fatal("update reached another room")
	}

	m.Leave(a)
	m.Update(a) // no room: nothing to send
	if cb.Count(playertest.IsPlayerUpdated) != 1 {
		t.Fatal("update sent for a player in no room")
	}
}

func TestEmptyRoomIDUsesDefault(t *testing.T) {
	m := lobby.NewManager()
	a, _ := playertest.NewPlayer(t, "1", "alice")
	m.Join(a, "")
	if a.RoomID() != lobby.DefaultRoom || len(m.Members(lobby.DefaultRoom)) != 1 {
		t.Fatalf("expected player in default room, got %q", a.RoomID())
	}
}

func TestLeaveAnnouncesAndDeletesEmptyRoom(t *testing.T) {
	m := lobby.NewManager()
	a, ca := playertest.NewPlayer(t, "1", "alice")
	b, _ := playertest.NewPlayer(t, "2", "bob")
	m.Join(a, "r")
	m.Join(b, "r")

	m.Leave(b)
	left := ca.WaitFor(t, playertest.IsPlayerLeft).GetPlayerLeft()
	if left.GetPlayerId() != "2" || b.RoomID() != "" {
		t.Fatalf("unexpected leave %v room=%q", left, b.RoomID())
	}
	m.Leave(a)
	if m.RoomCount() != 0 {
		t.Fatalf("empty room should be deleted, rooms=%d", m.RoomCount())
	}
	m.Leave(a) // not in a room: no-op
}

// Joining a second room must remove the player from the first, so no ghost
// member is left behind.
func TestJoinAnotherRoomLeavesThePrevious(t *testing.T) {
	m := lobby.NewManager()
	a, _ := playertest.NewPlayer(t, "1", "alice")
	b, cb := playertest.NewPlayer(t, "2", "bob")
	m.Join(a, "x")
	m.Join(b, "x")
	m.Join(a, "y")

	if got := m.Members("x"); !reflect.DeepEqual(got, []string{"2"}) {
		t.Fatalf("room x members = %v, want [2]", got)
	}
	if got := m.Members("y"); !reflect.DeepEqual(got, []string{"1"}) {
		t.Fatalf("room y members = %v, want [1]", got)
	}
	cb.WaitFor(t, playertest.IsPlayerLeft)

	// Chat in x no longer reaches a.
	if err := m.Broadcast(b, "hi x"); err != nil {
		t.Fatal(err)
	}
	cb.WaitFor(t, playertest.IsChat)

	m.Leave(a)
	m.Leave(b)
	if m.RoomCount() != 0 {
		t.Fatalf("rooms left behind: %d", m.RoomCount())
	}
}

func TestBroadcastReachesRoomOnly(t *testing.T) {
	m := lobby.NewManager()
	a, ca := playertest.NewPlayer(t, "1", "alice")
	b, cb := playertest.NewPlayer(t, "2", "bob")
	c, cc := playertest.NewPlayer(t, "3", "carol")
	m.Join(a, "r")
	m.Join(b, "r")
	m.Join(c, "other")

	if err := m.Broadcast(a, "hello"); err != nil {
		t.Fatal(err)
	}
	for _, conn := range []*playertest.Conn{ca, cb} {
		msg := conn.WaitFor(t, playertest.IsChat).GetChatBroadcast()
		if msg.GetText() != "hello" || msg.GetPlayerId() != "1" || msg.GetPlayerName() != "alice" {
			t.Fatalf("unexpected chat %v", msg)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if cc.Count(playertest.IsChat) != 0 {
		t.Fatal("chat leaked to another room")
	}
}

func TestBroadcastOutsideRoomFails(t *testing.T) {
	m := lobby.NewManager()
	a, _ := playertest.NewPlayer(t, "1", "alice")
	if err := m.Broadcast(a, "hello"); !errors.Is(err, lobby.ErrNotInRoom) {
		t.Fatalf("got %v, want ErrNotInRoom", err)
	}
}

// The last member leaving while another joins must never strand the joiner
// in a room the manager no longer tracks.
func TestConcurrentJoinLeaveKeepsRoomsConsistent(t *testing.T) {
	m := lobby.NewManager()
	const n = 40
	players := make([]*player.Player, n)
	for i := range players {
		players[i], _ = playertest.NewPlayer(t, strconv.Itoa(i), "p")
	}
	var wg sync.WaitGroup
	for i, p := range players {
		wg.Add(1)
		go func(i int, p *player.Player) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				m.Join(p, "r"+strconv.Itoa((i+j)%3))
				_ = m.Broadcast(p, "x")
				m.Leave(p)
			}
			m.Join(p, "final")
		}(i, p)
	}
	wg.Wait()
	if got := len(m.Members("final")); got != n {
		t.Fatalf("final room has %d members, want %d", got, n)
	}
	if m.RoomCount() != 1 {
		t.Fatalf("rooms = %d, want only the final room", m.RoomCount())
	}
	for _, p := range players {
		if err := m.Broadcast(p, "done"); err != nil {
			t.Fatalf("player %s stranded: %v", p.ID, err)
		}
	}
}

func TestStalledMemberDoesNotBlockRoom(t *testing.T) {
	m := lobby.NewManager()
	stalled := playertest.NewConn()
	stalled.Stall = true
	s := player.New("s", "stalled", player.DefaultElo, stalled)
	t.Cleanup(s.Close)
	a, ca := playertest.NewPlayer(t, "1", "alice")
	m.Join(s, "r")
	m.Join(a, "r")

	done := make(chan struct{})
	go func() {
		// Enough to overflow the stalled member's queue; paced so the
		// healthy member's writer keeps up.
		for i := 0; i < 100; i++ {
			_ = m.Broadcast(a, "spam")
			if i%8 == 0 {
				time.Sleep(time.Millisecond)
			}
		}
		m.Leave(a)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("room blocked by a member that stopped reading")
	}
	ca.WaitFor(t, playertest.IsChat)
	if a.Closed() {
		t.Fatal("healthy member should stay connected")
	}
	if !s.Closed() {
		t.Fatal("stalled member should be disconnected")
	}
}
