package ws_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tiennm99dev/mtplay/internal/game"
	"github.com/tiennm99dev/mtplay/internal/game/nim"
	"github.com/tiennm99dev/mtplay/internal/lobby"
	"github.com/tiennm99dev/mtplay/internal/matchmaking"
	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/internal/ws"
	"github.com/tiennm99dev/mtplay/pkg/pb"
	"google.golang.org/protobuf/proto"
)

type env struct {
	srv   *httptest.Server
	games *game.Manager
	lobby *lobby.Manager
}

func newEnv(t *testing.T, origins ...string) *env {
	t.Helper()
	return newEnvWith(t, nil, nil, origins...)
}

// newEnvWith runs before on the game manager ahead of ws.NewHandler, and
// configure on the handler after it; either may be nil.
func newEnvWith(t *testing.T, before func(*game.Manager), configure func(*ws.Handler), origins ...string) *env {
	t.Helper()
	return newEnvFor(t, nim.New, before, configure, origins...)
}

// newEnvFor is newEnvWith for another game.
func newEnvFor(t *testing.T, newGame game.Factory, before func(*game.Manager), configure func(*ws.Handler), origins ...string) *env {
	t.Helper()
	lb := lobby.NewManager()
	games := game.NewManager(newGame)
	if before != nil {
		before(games)
	}
	mm := matchmaking.New(matchmaking.Config{
		Interval: 10 * time.Millisecond,
		InGame:   func(id string) bool { return games.GetByPlayer(id) != nil },
		OnMatch: func(players []*player.Player, id string) error {
			_, err := games.Create(id, players)
			return err
		},
	})
	mm.Start()
	h := ws.NewHandler(lb, mm, games, origins)
	if configure != nil {
		configure(h)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		mm.Stop()
	})
	return &env{srv: srv, games: games, lobby: lb}
}

func (e *env) url() string { return "ws" + strings.TrimPrefix(e.srv.URL, "http") }

type client struct {
	t    *testing.T
	conn *websocket.Conn
	in   chan *pb.Envelope
	id   string
}

func (e *env) dial(t *testing.T) *client {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(e.url(), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	c := &client{t: t, conn: conn, in: make(chan *pb.Envelope, 256)}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		defer close(c.in)
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			m := &pb.Envelope{}
			if proto.Unmarshal(data, m) == nil {
				c.in <- m
			}
		}
	}()
	c.id = c.expect(func(m *pb.Envelope) bool { return m.GetWelcome() != nil }).GetWelcome().GetPlayer().GetId()
	return c
}

func (c *client) send(m *pb.Envelope) {
	c.t.Helper()
	data, err := proto.Marshal(m)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := c.conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
		c.t.Fatalf("write: %v", err)
	}
}

// expect skips messages until one matches.
func (c *client) expect(match func(*pb.Envelope) bool) *pb.Envelope {
	c.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-c.in:
			if !ok {
				c.t.Fatal("connection closed while waiting")
			}
			if match(m) {
				return m
			}
		case <-timeout:
			c.t.Fatal("timed out waiting for message")
		}
	}
}

func (c *client) expectError(code int32) *pb.Error {
	c.t.Helper()
	e := c.expect(func(m *pb.Envelope) bool { return m.GetError() != nil }).GetError()
	if e.GetCode() != code {
		c.t.Fatalf("error code %d (%s), want %d", e.GetCode(), e.GetMessage(), code)
	}
	return e
}

// expectClosed waits for the server to close the connection.
func (c *client) expectClosed() {
	c.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-c.in:
			if !ok {
				return
			}
		case <-timeout:
			c.t.Fatal("connection not closed")
		}
	}
}

func joinLobby(name, room string) *pb.Envelope {
	return &pb.Envelope{Payload: &pb.Envelope_JoinLobby{JoinLobby: &pb.JoinLobbyRequest{PlayerName: name, RoomId: room}}}
}

func chat(text string) *pb.Envelope {
	return &pb.Envelope{Payload: &pb.Envelope_Chat{Chat: &pb.ChatMessage{Text: text}}}
}

func queue() *pb.Envelope {
	return &pb.Envelope{Payload: &pb.Envelope_Queue{Queue: &pb.QueueRequest{}}}
}

func takeMsg(n byte) *pb.Envelope {
	return &pb.Envelope{Payload: &pb.Envelope_GameAction{GameAction: &pb.GameAction{ActionType: nim.ActionTake, Data: []byte{n}}}}
}

func isMatch(m *pb.Envelope) bool { return m.GetMatchFound() != nil }
func isState(m *pb.Envelope) bool { return m.GetGameState() != nil }
func isOver(m *pb.Envelope) bool  { return m.GetGameOver() != nil }

// match queues both clients and returns them in turn order.
func match(t *testing.T, a, b *client) (first, second *client) {
	t.Helper()
	a.send(queue())
	b.send(queue())
	mf := a.expect(isMatch).GetMatchFound()
	b.expect(isMatch)
	if mf.GetPlayers()[0].GetId() == a.id {
		return a, b
	}
	return b, a
}

func TestConcurrentConnectsGetUniqueIDs(t *testing.T) {
	e := newEnv(t)
	const n = 20
	ids := make(chan string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, _, err := websocket.DefaultDialer.Dial(e.url(), nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			_, data, err := conn.ReadMessage()
			if err != nil {
				t.Error(err)
				return
			}
			m := &pb.Envelope{}
			_ = proto.Unmarshal(data, m)
			ids <- m.GetWelcome().GetPlayer().GetId()
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		if id == "" || seen[id] {
			t.Fatalf("duplicate or empty player id %q", id)
		}
		seen[id] = true
	}
	if len(seen) != n {
		t.Fatalf("got %d ids, want %d", len(seen), n)
	}
}

func TestLobbyJoinAndChat(t *testing.T) {
	e := newEnv(t)
	a, b := e.dial(t), e.dial(t)
	a.send(joinLobby("  alice  ", "r"))
	a.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil })
	b.send(joinLobby(strings.Repeat("b", 100), "r"))
	st := b.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil }).GetLobbyState()
	if len(st.GetPlayers()) != 2 {
		t.Fatalf("lobby state %v", st)
	}
	joined := a.expect(func(m *pb.Envelope) bool { return m.GetPlayerJoined() != nil }).GetPlayerJoined()
	if len([]rune(joined.GetPlayer().GetName())) != ws.MaxNameLen {
		t.Fatalf("long name not capped: %q", joined.GetPlayer().GetName())
	}

	b.send(chat("hi all"))
	msg := a.expect(func(m *pb.Envelope) bool { return m.GetChatBroadcast() != nil }).GetChatBroadcast()
	if msg.GetText() != "hi all" || msg.GetPlayerId() != b.id {
		t.Fatalf("unexpected chat %v", msg)
	}
	a.send(chat("hey"))
	got := b.expect(func(m *pb.Envelope) bool { return m.GetChatBroadcast().GetText() == "hey" }).GetChatBroadcast()
	if got.GetPlayerName() != "alice" {
		t.Fatalf("name not trimmed: %q", got.GetPlayerName())
	}

	b.send(&pb.Envelope{Payload: &pb.Envelope_LeaveLobby{LeaveLobby: &pb.LeaveLobbyRequest{}}})
	a.expect(func(m *pb.Envelope) bool { return m.GetPlayerLeft().GetPlayerId() == b.id })
}

func TestRoomIDValidation(t *testing.T) {
	e := newEnv(t)
	a := e.dial(t)
	a.send(joinLobby("alice", strings.Repeat("r", ws.MaxRoomLen+1)))
	if code := a.expect(func(m *pb.Envelope) bool { return m.GetError() != nil }).GetError().GetCode(); code != ws.CodeBadRequest {
		t.Fatalf("long room id: code %d, want %d", code, ws.CodeBadRequest)
	}
	a.send(joinLobby("alice", "bad\x00room"))
	if code := a.expect(func(m *pb.Envelope) bool { return m.GetError() != nil }).GetError().GetCode(); code != ws.CodeBadRequest {
		t.Fatalf("control char room id: code %d, want %d", code, ws.CodeBadRequest)
	}
	a.send(joinLobby("alice", "  r  "))
	if id := a.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil }).GetLobbyState().GetRoomId(); id != "r" {
		t.Fatalf("room id not trimmed: %q", id)
	}
}

func TestChatValidation(t *testing.T) {
	e := newEnv(t)
	a := e.dial(t)
	a.send(chat("nobody hears this"))
	a.expectError(ws.CodeNotFound)
	a.send(joinLobby("a", ""))
	a.send(chat("   "))
	a.expectError(ws.CodeBadRequest)
	a.send(chat(strings.Repeat("x", ws.MaxChatLen+1)))
	a.expectError(ws.CodeBadRequest)
}

func TestBadMessages(t *testing.T) {
	e := newEnv(t)
	a := e.dial(t)
	if err := a.conn.WriteMessage(websocket.BinaryMessage, []byte{0xff, 0xff, 0xff}); err != nil {
		t.Fatal(err)
	}
	a.expectError(ws.CodeBadRequest)
	a.send(&pb.Envelope{Payload: &pb.Envelope_Error{Error: &pb.Error{}}})
	a.expectError(ws.CodeBadRequest)
	a.send(takeMsg(1))
	a.expectError(ws.CodeNotFound)
}

func TestFullGameOverWebSocket(t *testing.T) {
	e := newEnv(t)
	first, second := match(t, e.dial(t), e.dial(t))

	st := first.expect(isState).GetGameState()
	if st.GetCurrentTurn() != first.id || st.GetTurnNumber() != 1 {
		t.Fatalf("opening state %v", st)
	}
	second.expect(isState)

	second.send(takeMsg(1))
	second.expectError(ws.CodeForbidden)
	first.send(takeMsg(9))
	first.expectError(ws.CodeBadRequest)

	// Re-queueing mid-game is refused.
	first.send(queue())
	first.expectError(ws.CodeConflict)

	players := []*client{first, second}
	for i := 0; i < nim.StartPile/nim.MaxTake; i++ {
		players[i%2].send(takeMsg(nim.MaxTake))
		for _, c := range players {
			c.expect(func(m *pb.Envelope) bool { return m.GetGameState().GetTurnNumber() == int32(i+2) })
		}
	}
	for _, c := range players {
		over := c.expect(isOver).GetGameOver()
		if over.GetWinnerId() != first.id {
			t.Fatalf("winner %q, want %q", over.GetWinnerId(), first.id)
		}
		if over.GetScores()[first.id] <= player.DefaultElo || over.GetScores()[second.id] >= player.DefaultElo {
			t.Fatalf("ratings not updated: %v", over.GetScores())
		}
	}
	if e.games.Count() != 0 {
		t.Fatal("finished session not removed")
	}

	// After the game both can queue again and are matched afresh.
	first.send(queue())
	second.send(queue())
	first.expect(isMatch)
	second.expect(isMatch)
}

// After a game the room sees both players' new ratings.
func TestGameOverUpdatesLobbyRatings(t *testing.T) {
	e := newEnv(t)
	a, b, watcher := e.dial(t), e.dial(t), e.dial(t)
	for _, c := range []*client{a, b, watcher} {
		c.send(joinLobby("p", "room"))
		c.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil })
	}
	first, second := match(t, a, b)
	players := []*client{first, second}
	for i := 0; i < nim.StartPile/nim.MaxTake; i++ {
		players[i%2].send(takeMsg(nim.MaxTake))
		for _, c := range players {
			c.expect(func(m *pb.Envelope) bool { return m.GetGameState().GetTurnNumber() == int32(i+2) })
		}
	}
	scores := first.expect(isOver).GetGameOver().GetScores()
	for _, c := range []*client{first, second, watcher} {
		seen := map[string]int32{}
		for len(seen) < 2 {
			p := c.expect(func(m *pb.Envelope) bool { return m.GetPlayerUpdated() != nil }).GetPlayerUpdated().GetPlayer()
			seen[p.GetId()] = p.GetElo()
		}
		for _, p := range players {
			if seen[p.id] != scores[p.id] || seen[p.id] == player.DefaultElo {
				t.Fatalf("player %s updated to %d, want %d", p.id, seen[p.id], scores[p.id])
			}
		}
	}
}

// OnGameOver hooks a game adds before or after ws.NewHandler all run, and
// none of them stops the lobby rating updates.
func TestGameHooksKeepLobbyUpdates(t *testing.T) {
	ended := make(chan string, 2)
	e := newEnvWith(t, func(g *game.Manager) {
		g.OnGameOver(func(s *game.Session) { ended <- "before:" + s.ID })
	}, nil)
	e.games.OnGameOver(func(s *game.Session) { ended <- "after:" + s.ID })

	a, b := e.dial(t), e.dial(t)
	for _, c := range []*client{a, b} {
		c.send(joinLobby("p", "room"))
		c.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil })
	}
	first, second := match(t, a, b)
	first.send(takeMsg(nim.MaxTake))
	first.expect(func(m *pb.Envelope) bool { return m.GetGameState().GetTurnNumber() == 2 })
	_ = second.conn.Close()
	first.expect(isOver)
	first.expect(func(m *pb.Envelope) bool { return m.GetPlayerUpdated().GetPlayer().GetId() == first.id })

	var got []string
	for len(got) < 2 {
		select {
		case h := <-ended:
			got = append(got, strings.SplitN(h, ":", 2)[0])
		case <-time.After(5 * time.Second):
			t.Fatalf("hooks run: %v", got)
		}
	}
	if got[0] != "before" || got[1] != "after" {
		t.Fatalf("hooks ran as %v, want before then after", got)
	}
}

// A forfeit also updates the remaining player's rating in the lobby.
func TestForfeitUpdatesLobbyRating(t *testing.T) {
	e := newEnv(t)
	a, b := e.dial(t), e.dial(t)
	for _, c := range []*client{a, b} {
		c.send(joinLobby("p", "room"))
		c.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil })
	}
	first, second := match(t, a, b)
	_ = first.conn.Close()
	p := second.expect(func(m *pb.Envelope) bool { return m.GetPlayerUpdated() != nil }).GetPlayerUpdated().GetPlayer()
	if p.GetId() != second.id || p.GetElo() <= player.DefaultElo {
		t.Fatalf("unexpected update %v", p)
	}
}

func TestDisconnectMidGameForfeits(t *testing.T) {
	e := newEnv(t)
	first, second := match(t, e.dial(t), e.dial(t))
	second.expect(isState)

	_ = first.conn.Close() // leaves on its own turn
	over := second.expect(isOver).GetGameOver()
	if over.GetWinnerId() != second.id || over.GetReason() != game.ReasonForfeit {
		t.Fatalf("unexpected GameOver %v", over)
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.games.Count() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("abandoned session not removed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	second.send(takeMsg(1))
	second.expectError(ws.CodeNotFound)
}

func TestDisconnectLeavesLobbyAndQueue(t *testing.T) {
	e := newEnv(t)
	a, b := e.dial(t), e.dial(t)
	a.send(joinLobby("a", "r"))
	a.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil })
	b.send(joinLobby("b", "r"))
	a.expect(func(m *pb.Envelope) bool { return m.GetPlayerJoined() != nil })
	b.send(queue())
	b.send(&pb.Envelope{Payload: &pb.Envelope_CancelQueue{CancelQueue: &pb.CancelQueueRequest{}}})
	_ = b.conn.Close()
	a.expect(func(m *pb.Envelope) bool { return m.GetPlayerLeft().GetPlayerId() == b.id })
	if got := e.lobby.Members("r"); len(got) != 1 {
		t.Fatalf("members after disconnect = %v", got)
	}
}

func TestOversizedFrameClosesConnection(t *testing.T) {
	e := newEnv(t)
	a := e.dial(t)
	big := make([]byte, ws.MaxMessageSize+1)
	_ = a.conn.WriteMessage(websocket.BinaryMessage, big)
	a.expectClosed()
}

func TestOriginCheck(t *testing.T) {
	e := newEnv(t, "https://game.example.com")
	dial := func(origin string) error {
		h := http.Header{}
		if origin != "" {
			h.Set("Origin", origin)
		}
		conn, _, err := websocket.DefaultDialer.Dial(e.url(), h)
		if err == nil {
			conn.Close()
		}
		return err
	}
	if err := dial("https://evil.example.net"); err == nil {
		t.Fatal("foreign origin should be rejected")
	}
	if err := dial("https://game.example.com"); err != nil {
		t.Fatalf("allowed origin rejected: %v", err)
	}
	if err := dial(e.srv.URL); err != nil {
		t.Fatalf("same origin rejected: %v", err)
	}
	if err := dial(""); err != nil {
		t.Fatalf("non-browser client rejected: %v", err)
	}
}

// The server rates players itself; a client-supplied elo cannot pick the
// opponent bracket.
func TestClientEloIsIgnored(t *testing.T) {
	e := newEnv(t)
	a, b := e.dial(t), e.dial(t)
	for i, elo := range []int32{2147483647, -1} {
		//lint:ignore SA1019 the deprecated field is set on purpose, to prove the server ignores it
		env := &pb.Envelope{Payload: &pb.Envelope_Queue{Queue: &pb.QueueRequest{Elo: elo}}}
		[]*client{a, b}[i].send(env)
	}
	mf := a.expect(isMatch).GetMatchFound()
	for _, p := range mf.GetPlayers() {
		if p.GetElo() != player.DefaultElo {
			t.Fatalf("player %s has elo %d, want server rating %d", p.GetId(), p.GetElo(), player.DefaultElo)
		}
	}
}

// A client may act as soon as MatchFound arrives: the session already exists.
func TestActionRightAfterMatchFound(t *testing.T) {
	e := newEnv(t)
	a, b := e.dial(t), e.dial(t)
	a.send(queue())
	b.send(queue())
	mf := a.expect(isMatch).GetMatchFound()
	b.expect(isMatch)
	first := a
	if mf.GetPlayers()[0].GetId() == b.id {
		first = b
	}
	first.send(takeMsg(1))
	got := first.expect(func(m *pb.Envelope) bool {
		return m.GetError() != nil || m.GetGameState().GetTurnNumber() == 2
	})
	if got.GetError() != nil {
		t.Fatalf("early action rejected: %v", got.GetError())
	}
}

func TestCancelAfterMatchIsReported(t *testing.T) {
	e := newEnv(t)
	a, _ := match(t, e.dial(t), e.dial(t))
	a.send(&pb.Envelope{Payload: &pb.Envelope_CancelQueue{CancelQueue: &pb.CancelQueueRequest{}}})
	a.expectError(ws.CodeConflict)
}

// A peer that stops answering pings is dropped, and its opponent wins.
func TestSilentPeerIsDroppedAndForfeits(t *testing.T) {
	// The pong wait leaves a loaded host time to match the two and for b to
	// answer pings; being slow only delays the forfeit.
	e := newEnvWith(t, nil, func(h *ws.Handler) { h.SetKeepalive(50*time.Millisecond, time.Second) })
	b := e.dial(t)

	// A raw client that queues and then never reads, so it never answers pings.
	silent, _, err := websocket.DefaultDialer.Dial(e.url(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	data, _ := proto.Marshal(queue())
	if err := silent.WriteMessage(websocket.BinaryMessage, data); err != nil {
		t.Fatal(err)
	}
	b.send(queue())
	b.expect(isMatch)
	over := b.expect(isOver).GetGameOver()
	if over.GetWinnerId() != b.id || over.GetReason() != game.ReasonForfeit {
		t.Fatalf("unexpected GameOver %v", over)
	}
}

// A live client that answers pings stays connected past the pong wait.
func TestRespondingPeerStaysConnected(t *testing.T) {
	// The pong wait leaves a loaded host plenty of time to answer a ping;
	// the sleep spans several waits.
	e := newEnvWith(t, nil, func(h *ws.Handler) { h.SetKeepalive(50*time.Millisecond, time.Second) })
	a := e.dial(t)
	time.Sleep(2500 * time.Millisecond)
	a.send(chat("still here"))
	a.expectError(ws.CodeNotFound) // not in a room, but the server answered
}

// Chat over the per-connection limit is refused with 429 and dropped; the
// sender stays connected and other players are unaffected.
func TestChatRateLimit(t *testing.T) {
	e := newEnvWith(t, nil, func(h *ws.Handler) {
		h.SetRateLimits(ws.RateLimit{Rate: 0.001, Burst: 3}, ws.DefaultMessageLimit)
	})
	spammer, other := e.dial(t), e.dial(t)
	for _, c := range []*client{spammer, other} {
		c.send(joinLobby("p", "room"))
		c.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil })
	}
	for i := 0; i < 5; i++ {
		spammer.send(chat(fmt.Sprintf("line %d", i)))
	}
	// Exactly the burst gets through; each extra line is answered with 429.
	for i := 0; i < 2; i++ {
		spammer.expectError(ws.CodeTooManyRequests)
	}
	other.send(chat("from other"))
	var got []string
	for {
		m := other.expect(func(m *pb.Envelope) bool { return m.GetChatBroadcast() != nil }).GetChatBroadcast()
		if m.GetPlayerId() == other.id {
			break
		}
		got = append(got, m.GetText())
	}
	if want := []string{"line 0", "line 1", "line 2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("other saw %v, want %v", got, want)
	}
	// The spammer is still connected and served.
	spammer.expect(func(m *pb.Envelope) bool { return m.GetChatBroadcast().GetText() == "from other" })
	spammer.send(queue())
	other.send(queue())
	spammer.expect(isMatch)
	other.expect(isMatch)
}

// The looser limit covers every message type.
func TestMessageRateLimit(t *testing.T) {
	e := newEnvWith(t, nil, func(h *ws.Handler) {
		h.SetRateLimits(ws.DefaultChatLimit, ws.RateLimit{Rate: 0.001, Burst: 2})
		h.SetJoinLimit(ws.RateLimit{}) // only the general limit applies
	})
	a := e.dial(t)
	a.send(joinLobby("a", ""))
	a.send(joinLobby("a", ""))
	// Over the burst: dropped, so a never moves to the other room.
	a.send(joinLobby("a", "other"))
	a.expectError(ws.CodeTooManyRequests)
	if got := e.lobby.Members("default"); !reflect.DeepEqual(got, []string{a.id}) {
		t.Fatalf("default room = %v, want only %s", got, a.id)
	}
	if got := e.lobby.Members("other"); got != nil {
		t.Fatalf("dropped join reached room other: %v", got)
	}
}

// Every join tells the room the player's name, so joins have their own
// tight limit: rejoining, leaving and rejoining, or hopping between rooms
// cannot push names to a room faster than it allows.
func TestJoinRateLimit(t *testing.T) {
	for name, joins := range map[string][]*pb.Envelope{
		"same room": {joinLobby("spam 0", "r"), joinLobby("spam 1", "r"), joinLobby("spam 2", "r"), joinLobby("spam 3", "r")},
		"leave and rejoin": {
			joinLobby("spam 0", "r"), leaveLobby(), joinLobby("spam 1", "r"), leaveLobby(),
			joinLobby("spam 2", "r"), leaveLobby(), joinLobby("spam 3", "r"),
		},
		"two rooms": {joinLobby("spam 0", "r"), joinLobby("spam 1", "s"), joinLobby("spam 2", "r"), joinLobby("spam 3", "s")},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnvWith(t, nil, func(h *ws.Handler) { h.SetJoinLimit(ws.RateLimit{Rate: 0.001, Burst: 2}) })
			victim, spammer := e.dial(t), e.dial(t)
			victim.send(joinLobby("victim", "r"))
			victim.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil })
			for _, m := range joins {
				spammer.send(m)
			}
			// Two joins pass; each later one is refused. Once the last 429
			// is back, everything the spam sent the victim is queued ahead
			// of the victim's own chat, which marks the end.
			spammer.expectError(ws.CodeTooManyRequests)
			spammer.expectError(ws.CodeTooManyRequests)
			victim.send(chat("end"))
			var names []string
			for {
				m := victim.expect(func(m *pb.Envelope) bool {
					return m.GetPlayerJoined() != nil || m.GetChatBroadcast() != nil
				})
				if m.GetChatBroadcast() != nil {
					break
				}
				names = append(names, m.GetPlayerJoined().GetPlayer().GetName())
			}
			if len(names) > 2 {
				t.Fatalf("victim saw %d joins %v, want at most 2", len(names), names)
			}
		})
	}
}

func leaveLobby() *pb.Envelope {
	return &pb.Envelope{Payload: &pb.Envelope_LeaveLobby{LeaveLobby: &pb.LeaveLobbyRequest{}}}
}

// A bucket refills over time, so a player who slows down may chat again.
// The refill arithmetic itself is tested with a fixed clock in
// rate_limit_test.go; here "two" has a whole second to be refused.
func TestChatRateLimitRefills(t *testing.T) {
	e := newEnvWith(t, nil, func(h *ws.Handler) {
		h.SetRateLimits(ws.RateLimit{Rate: 1, Burst: 1}, ws.DefaultMessageLimit)
	})
	a := e.dial(t)
	a.send(joinLobby("a", ""))
	a.send(chat("one"))
	a.send(chat("two"))
	a.expectError(ws.CodeTooManyRequests)
	time.Sleep(1100 * time.Millisecond)
	a.send(chat("three"))
	a.expect(func(m *pb.Envelope) bool { return m.GetChatBroadcast().GetText() == "three" })
}

// dialStatus dials with header and returns the HTTP status of a refused
// upgrade, or 101 with the open connection.
func (e *env) dialStatus(t *testing.T, header http.Header) (int, *websocket.Conn) {
	t.Helper()
	conn, resp, err := websocket.DefaultDialer.Dial(e.url(), header)
	if err == nil {
		t.Cleanup(func() { _ = conn.Close() })
		return http.StatusSwitchingProtocols, conn
	}
	if resp == nil {
		t.Fatalf("dial: %v", err)
	}
	return resp.StatusCode, nil
}

// Connections are capped per client address and in total; a closed
// connection frees its slot.
func TestConnectionLimits(t *testing.T) {
	t.Run("per address", func(t *testing.T) {
		e := newEnvWith(t, nil, func(h *ws.Handler) { h.SetConnectionLimits(0, 2) })
		e.dial(t)
		second := e.dial(t)
		if code, _ := e.dialStatus(t, nil); code != http.StatusTooManyRequests {
			t.Fatalf("third connection: status %d, want 429", code)
		}
		_ = second.conn.Close()
		second.expectClosed()
		waitFor(t, func() bool { code, _ := e.dialStatus(t, nil); return code == http.StatusSwitchingProtocols })
	})
	t.Run("total", func(t *testing.T) {
		e := newEnvWith(t, nil, func(h *ws.Handler) { h.SetConnectionLimits(1, 0) })
		e.dial(t)
		if code, _ := e.dialStatus(t, nil); code != http.StatusServiceUnavailable {
			t.Fatalf("second connection: status %d, want 503", code)
		}
	})
	t.Run("client address header", func(t *testing.T) {
		e := newEnvWith(t, nil, func(h *ws.Handler) {
			h.SetConnectionLimits(0, 1)
			h.SetClientIPHeader("X-Real-IP")
		})
		from := func(ip string) http.Header { return http.Header{"X-Real-IP": {ip}} }
		if code, _ := e.dialStatus(t, from("203.0.113.1")); code != http.StatusSwitchingProtocols {
			t.Fatalf("first address: status %d", code)
		}
		if code, _ := e.dialStatus(t, from("203.0.113.2")); code != http.StatusSwitchingProtocols {
			t.Fatalf("second address: status %d", code)
		}
		if code, _ := e.dialStatus(t, from("203.0.113.1")); code != http.StatusTooManyRequests {
			t.Fatalf("repeated address: status %d, want 429", code)
		}
	})
}

// waitFor polls cond until it holds or five seconds pass.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func resignMsg() *pb.Envelope {
	return &pb.Envelope{Payload: &pb.Envelope_Resign{Resign: &pb.ResignRequest{}}}
}

func TestResignOverWebSocket(t *testing.T) {
	e := newEnv(t)
	a := e.dial(t)
	a.send(resignMsg())
	a.expectError(ws.CodeNotFound)

	first, second := match(t, a, e.dial(t))
	second.send(resignMsg()) // on the opponent's turn
	for _, c := range []*client{first, second} {
		over := c.expect(isOver).GetGameOver()
		if over.GetWinnerId() != first.id || over.GetReason() != game.ReasonResign {
			t.Fatalf("GameOver %v", over)
		}
	}
}

// A game whose code panics ends with an error to both players; the server
// keeps serving them and new connections.
func TestPanickingGameDoesNotCrashServer(t *testing.T) {
	e := newEnvFor(t, func(ids []string) game.Game { return applyPanics{nim.New(ids)} }, nil, nil)
	first, second := match(t, e.dial(t), e.dial(t))
	first.send(takeMsg(1))
	for _, c := range []*client{first, second} {
		if over := c.expect(isOver).GetGameOver(); over.GetReason() != game.ReasonGameError {
			t.Fatalf("GameOver %v", over)
		}
		c.expectError(ws.CodeInternal)
	}
	if e.games.Count() != 0 {
		t.Fatal("failed session left behind")
	}
	// Both can queue again, and a new connection is served.
	match(t, first, second)
	e.dial(t)
}

type applyPanics struct{ game.Game }

func (applyPanics) Apply(string, *pb.GameAction) error { panic("bug") }

// Every frame is charged to the general limit before it is decoded, so
// malformed frames, even at the largest allowed size, use it up. A dropped
// frame's 429 names the request it carried, or none when it was garbage.
func TestMalformedFramesUseGeneralLimit(t *testing.T) {
	e := newEnvWith(t, nil, func(h *ws.Handler) {
		h.SetRateLimits(ws.DefaultChatLimit, ws.RateLimit{Rate: 0.001, Burst: 3})
	})
	a := e.dial(t)
	garbage := func(n int) {
		t.Helper()
		if err := a.conn.WriteMessage(websocket.BinaryMessage, []byte(strings.Repeat("\xff", n))); err != nil {
			t.Fatal(err)
		}
	}
	garbage(3)
	garbage(3)
	garbage(ws.MaxMessageSize)
	for range 3 {
		a.expectError(ws.CodeBadRequest)
	}
	queueField := int32((&pb.Envelope{}).ProtoReflect().Descriptor().Fields().ByName("queue").Number())
	a.send(queue())
	if got := a.expectError(ws.CodeTooManyRequests).GetRequestField(); got != queueField {
		t.Fatalf("dropped queue request: request_field %d, want %d", got, queueField)
	}
	garbage(3)
	if got := a.expectError(ws.CodeTooManyRequests).GetRequestField(); got != 0 {
		t.Fatalf("dropped garbage frame: request_field %d, want 0", got)
	}
	// The dropped Queue never reached the matchmaker: a second player
	// queueing finds no opponent.
	b := e.dial(t)
	b.send(queue())
	quiet := time.After(200 * time.Millisecond)
	for {
		select {
		case m := <-b.in:
			if isMatch(m) {
				t.Fatal("dropped queue request was matched")
			}
		case <-quiet:
			return
		}
	}
}

// A plain GET that fails the upgrade gives back its connection slot.
func TestFailedUpgradeReleasesSlot(t *testing.T) {
	e := newEnvWith(t, nil, func(h *ws.Handler) { h.SetConnectionLimits(1, 1) })
	for range 3 {
		resp, err := http.Get(e.srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("plain GET: status %d, want 400 from the failed upgrade", resp.StatusCode)
		}
	}
	waitFor(t, func() bool { code, _ := e.dialStatus(t, nil); return code == http.StatusSwitchingProtocols })
}
