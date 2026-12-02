package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tiennm99dev/mtplay/internal/game"
	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/internal/server"
	"github.com/tiennm99dev/mtplay/internal/ws"
	"github.com/tiennm99dev/mtplay/pkg/pb"
	"github.com/tiennm99dev/mtplay/template/tictactoe"
	"google.golang.org/protobuf/proto"
)

func startServer(t *testing.T, static fstest.MapFS) *httptest.Server {
	t.Helper()
	return startServerWith(t, static, 0)
}

func startServerWith(t *testing.T, static fstest.MapFS, turnTimeout time.Duration) *httptest.Server {
	t.Helper()
	cfg := server.Config{TickInterval: 10 * time.Millisecond, TurnTimeout: turnTimeout}
	if static != nil {
		cfg.Static = static
	}
	app := newServer(cfg)
	srv := httptest.NewServer(app)
	t.Cleanup(func() {
		srv.Close()
		app.Stop()
	})
	return srv
}

type wsClient struct {
	t    *testing.T
	conn *websocket.Conn
	id   string
}

func dial(t *testing.T, srv *httptest.Server, name string) *wsClient {
	t.Helper()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	c := &wsClient{t: t, conn: conn}
	c.id = c.expect(func(m *pb.Envelope) bool { return m.GetWelcome() != nil }).GetWelcome().GetPlayer().GetId()
	c.send(&pb.Envelope{Payload: &pb.Envelope_JoinLobby{JoinLobby: &pb.JoinLobbyRequest{PlayerName: name}}})
	c.expect(func(m *pb.Envelope) bool { return m.GetLobbyState() != nil })
	return c
}

func (c *wsClient) send(m *pb.Envelope) {
	c.t.Helper()
	data, err := proto.Marshal(m)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := c.conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
		c.t.Fatal(err)
	}
}

// expect reads until a message matches, skipping others.
func (c *wsClient) expect(match func(*pb.Envelope) bool) *pb.Envelope {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			c.t.Fatalf("player %s: %v", c.id, err)
		}
		m := &pb.Envelope{}
		if err := proto.Unmarshal(data, m); err != nil {
			c.t.Fatal(err)
		}
		if match(m) {
			return m
		}
	}
}

func (c *wsClient) queue() {
	c.send(&pb.Envelope{Payload: &pb.Envelope_Queue{Queue: &pb.QueueRequest{}}})
}

func (c *wsClient) place(cell byte) {
	c.send(&pb.Envelope{Payload: &pb.Envelope_GameAction{GameAction: &pb.GameAction{
		ActionType: tictactoe.ActionPlace, Data: []byte{cell},
	}}})
}

func (c *wsClient) expectError(code int32) {
	c.t.Helper()
	if got := c.expect(func(m *pb.Envelope) bool { return m.GetError() != nil }).GetError(); got.GetCode() != code {
		c.t.Fatalf("error code %d (%s), want %d", got.GetCode(), got.GetMessage(), code)
	}
}

func (c *wsClient) expectTurn(turn int32) tictactoe.State {
	c.t.Helper()
	gs := c.expect(func(m *pb.Envelope) bool { return m.GetGameState().GetTurnNumber() == turn }).GetGameState()
	var st tictactoe.State
	if err := json.Unmarshal(gs.GetState(), &st); err != nil {
		c.t.Fatal(err)
	}
	return st
}

func isMatch(m *pb.Envelope) bool { return m.GetMatchFound() != nil }
func isOver(m *pb.Envelope) bool  { return m.GetGameOver() != nil }

// match queues both clients and returns them as (X, O) by MatchFound order.
func match(t *testing.T, a, b *wsClient) (x, o *wsClient) {
	t.Helper()
	a.queue()
	b.queue()
	mf := a.expect(isMatch).GetMatchFound()
	b.expect(isMatch)
	if len(mf.GetPlayers()) != 2 {
		t.Fatalf("MatchFound players %v", mf.GetPlayers())
	}
	if mf.GetPlayers()[0].GetId() == a.id {
		return a, b
	}
	return b, a
}

func TestFullGameOverWebSocket(t *testing.T) {
	srv := startServer(t, nil)
	alice, bob := dial(t, srv, "alice"), dial(t, srv, "bob")
	x, o := match(t, alice, bob)

	for _, c := range []*wsClient{x, o} {
		st := c.expectTurn(1)
		if !reflect.DeepEqual(st.Players, []string{x.id, o.id}) || st.Board != [tictactoe.Size]int{} {
			t.Fatalf("opening state %+v", st)
		}
	}

	// Out of turn, out of range and occupied moves are refused.
	o.place(4)
	o.expectError(ws.CodeForbidden)
	x.place(tictactoe.Size)
	x.expectError(ws.CodeBadRequest)

	// X takes the top row while O plays the middle row.
	moves := []struct {
		c    *wsClient
		cell byte
	}{{x, 0}, {o, 3}, {x, 1}, {o, 4}, {x, 2}}
	for i, m := range moves {
		m.c.place(m.cell)
		for _, c := range []*wsClient{x, o} {
			c.expectTurn(int32(i + 2))
		}
		if i == 1 {
			// X to move, but O's cell is taken: the move is refused.
			x.place(3)
			x.expectError(ws.CodeBadRequest)
		}
	}

	for _, c := range []*wsClient{x, o} {
		over := c.expect(isOver).GetGameOver()
		if over.GetWinnerId() != x.id || over.GetReason() != tictactoe.ReasonWin {
			t.Fatalf("GameOver %v, want winner %s", over, x.id)
		}
		if over.GetScores()[x.id] <= player.DefaultElo || over.GetScores()[o.id] >= player.DefaultElo {
			t.Fatalf("ratings not updated: %v", over.GetScores())
		}
	}

	// Play again: both re-queue the moment GameOver arrives and meet again.
	x2, o2 := match(t, x, o)
	x2.expectTurn(1)
	o2.expectTurn(1)
	x2.place(8)
	x2.expectTurn(2)

	// The opponent disconnecting mid-game ends it in the other's favour.
	_ = o2.conn.Close()
	over := x2.expect(isOver).GetGameOver()
	if over.GetWinnerId() != x2.id || over.GetReason() != game.ReasonForfeit {
		t.Fatalf("forfeit GameOver %v", over)
	}
}

func readClientSource(t *testing.T, name string) string {
	t.Helper()
	src, err := os.ReadFile("../../client/src/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// jsStringConst returns the value of `export const name = '...'` (either
// quote style, any spacing) in src, failing the test when it is missing.
func jsStringConst(t *testing.T, src, file, name string) string {
	t.Helper()
	re := regexp.MustCompile(`export\s+const\s+` + name + `\s*=\s*(?:'([^']*)'|"([^"]*)")`)
	m := re.FindStringSubmatch(src)
	if m == nil {
		t.Fatalf("client/src/%s: no string constant %s", file, name)
	}
	return m[1] + m[2]
}

// The client hard-codes values the server defines: the action type it
// sends, the error codes that end a search, and the board JSON keys it
// reads. Each must equal the server's. GameOver causes and Error request
// fields come from the generated schema, which the client package's
// descriptor test checks.
func TestClientConstantsMatchServer(t *testing.T) {
	protocol := readClientSource(t, "protocol.js")
	for name, want := range map[string]string{
		"ACTION_PLACE": tictactoe.ActionPlace,
	} {
		if got := jsStringConst(t, protocol, "protocol.js", name); got != want {
			t.Errorf("client %s = %q, server has %q", name, got, want)
		}
	}

	// A refused queue request and a game that failed to start end the search.
	gameState := readClientSource(t, "game-state.js")
	m := regexp.MustCompile(`const\s+ENDS_SEARCH\s*=\s*\[([^\]]*)\]`).FindStringSubmatch(gameState)
	if m == nil {
		t.Fatal("client/src/game-state.js: no ENDS_SEARCH array")
	}
	var codes []int
	for _, f := range strings.Split(m[1], ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		n, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("ENDS_SEARCH entry %q: %v", f, err)
		}
		codes = append(codes, n)
	}
	sort.Ints(codes)
	if want := []int{ws.CodeConflict, int(ws.CodeInternal)}; !reflect.DeepEqual(codes, want) {
		t.Errorf("client ENDS_SEARCH = %v, server codes are %v", codes, want)
	}

	// parseBoardState reads raw.<key> for every field of tictactoe.State.
	body := regexp.MustCompile(`(?s)export\s+function\s+parseBoardState\b.*?\n}`).FindString(protocol)
	if body == "" {
		t.Fatal("client/src/protocol.js: no parseBoardState function")
	}
	read := map[string]bool{}
	for _, k := range regexp.MustCompile(`\braw\.(\w+)`).FindAllStringSubmatch(body, -1) {
		read[k[1]] = true
	}
	keys := map[string]bool{}
	st := reflect.TypeOf(tictactoe.State{})
	for i := 0; i < st.NumField(); i++ {
		keys[strings.Split(st.Field(i).Tag.Get("json"), ",")[0]] = true
	}
	if !reflect.DeepEqual(read, keys) {
		t.Errorf("parseBoardState reads keys %v, tictactoe.State has %v", read, keys)
	}
}

// An idle player loses on time, and either player may resign.
func TestTimeoutAndResignOverWebSocket(t *testing.T) {
	srv := startServerWith(t, nil, 500*time.Millisecond)
	x, o := match(t, dial(t, srv, "a"), dial(t, srv, "b"))
	gs := x.expect(func(m *pb.Envelope) bool { return m.GetGameState() != nil }).GetGameState()
	if gs.GetTurnTimeLeftMs() != 500 {
		t.Fatalf("turn_time_left_ms = %d, want 500", gs.GetTurnTimeLeftMs())
	}
	for _, c := range []*wsClient{x, o} {
		over := c.expect(isOver).GetGameOver()
		if over.GetWinnerId() != o.id || over.GetReason() != game.ReasonTimeout {
			t.Fatalf("GameOver %v, want O to win on time", over)
		}
	}

	// The resign runs on a server whose turn clock cannot beat it.
	long := startServer(t, nil)
	x2, o2 := match(t, dial(t, long, "a"), dial(t, long, "b"))
	x2.send(&pb.Envelope{Payload: &pb.Envelope_Resign{Resign: &pb.ResignRequest{}}})
	for _, c := range []*wsClient{x2, o2} {
		over := c.expect(isOver).GetGameOver()
		if over.GetWinnerId() != o2.id || over.GetReason() != game.ReasonResign {
			t.Fatalf("GameOver %v, want O to win by resignation", over)
		}
	}
}

func TestDrawOverWebSocket(t *testing.T) {
	srv := startServer(t, nil)
	x, o := match(t, dial(t, srv, "a"), dial(t, srv, "b"))
	for i, cell := range []byte{0, 1, 2, 4, 3, 5, 7, 6, 8} {
		// Wait for each state, so the two connections cannot reorder moves.
		[]*wsClient{x, o}[i%2].place(cell)
		x.expectTurn(int32(i + 2))
		o.expectTurn(int32(i + 2))
	}
	for _, c := range []*wsClient{x, o} {
		over := c.expect(isOver).GetGameOver()
		if over.GetWinnerId() != "" || over.GetReason() != tictactoe.ReasonDraw {
			t.Fatalf("GameOver %v, want a draw", over)
		}
		if over.GetScores()[x.id] != player.DefaultElo || over.GetScores()[o.id] != player.DefaultElo {
			t.Fatalf("equal players keep their rating on a draw: %v", over.GetScores())
		}
	}
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestServesClientAndHealth(t *testing.T) {
	srv := startServer(t, fstest.MapFS{"index.html": {Data: []byte("<title>tic-tac-toe</title>")}})
	if code, body := get(t, srv.URL+"/"); code != http.StatusOK || !strings.Contains(body, "tic-tac-toe") {
		t.Fatalf("index: %d %q", code, body)
	}
	if code, body := get(t, srv.URL+"/health"); code != http.StatusOK || body != "ok" {
		t.Fatalf("health: %d %q", code, body)
	}
}

func TestUnbuiltClientExplainsWhatToRun(t *testing.T) {
	srv := startServer(t, nil)
	if code, body := get(t, srv.URL+"/"); code != http.StatusServiceUnavailable || !strings.Contains(body, "npm run build") {
		t.Fatalf("got %d %q", code, body)
	}
}
