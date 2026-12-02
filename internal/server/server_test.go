package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/tiennm99dev/mtplay/internal/game"
	"github.com/tiennm99dev/mtplay/internal/game/nim"
	"github.com/tiennm99dev/mtplay/pkg/pb"
	"google.golang.org/protobuf/proto"
)

func TestSplitList(t *testing.T) {
	got := SplitList(" https://a.example.com, ,https://b.example.com ")
	want := []string{"https://a.example.com", "https://b.example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if SplitList("") != nil {
		t.Fatal("empty list should be nil")
	}
}

func TestEnvDuration(t *testing.T) {
	t.Setenv("MTPLAY_TEST_DURATION", "")
	if d, err := EnvDuration("MTPLAY_TEST_DURATION"); d != 0 || err != nil {
		t.Fatalf("unset: %v %v", d, err)
	}
	t.Setenv("MTPLAY_TEST_DURATION", "90s")
	if d, err := EnvDuration("MTPLAY_TEST_DURATION"); d != 90*time.Second || err != nil {
		t.Fatalf("90s: %v %v", d, err)
	}
	t.Setenv("MTPLAY_TEST_DURATION", "soon")
	if _, err := EnvDuration("MTPLAY_TEST_DURATION"); err == nil {
		t.Fatal("bad duration accepted")
	}
}

func TestEnvConfig(t *testing.T) {
	t.Setenv("TURN_TIMEOUT", "45s")
	t.Setenv("ALLOWED_ORIGINS", "https://a.example.com, https://b.example.com")
	t.Setenv("MAX_CONNS", "100")
	t.Setenv("MAX_CONNS_PER_IP", "-1")
	t.Setenv("CLIENT_IP_HEADER", " X-Real-IP ")
	cfg, err := EnvConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TurnTimeout != 45*time.Second || len(cfg.AllowedOrigins) != 2 ||
		cfg.MaxConns != 100 || cfg.MaxConnsPerIP != -1 || cfg.ClientIPHeader != "X-Real-IP" {
		t.Fatalf("unexpected config %+v", cfg)
	}
	t.Setenv("MAX_CONNS", "many")
	if _, err := EnvConfig(); err == nil {
		t.Fatal("bad MAX_CONNS accepted")
	}
}

func TestServerHealthAndWebSocket(t *testing.T) {
	app := New(Config{Game: nim.New, TickInterval: 10 * time.Millisecond})
	defer app.Stop()
	srv := httptest.NewServer(app)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("health: %d %q", resp.StatusCode, body)
	}

	// Two clients queue and are matched into a game through the real wiring.
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	var conns []*websocket.Conn
	for i := 0; i < 2; i++ {
		c, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		data, _ := proto.Marshal(&pb.Envelope{Payload: &pb.Envelope_Queue{Queue: &pb.QueueRequest{}}})
		if err := c.WriteMessage(websocket.BinaryMessage, data); err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	for _, c := range conns {
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		for {
			_, data, err := c.ReadMessage()
			if err != nil {
				t.Fatalf("waiting for GameState: %v", err)
			}
			m := &pb.Envelope{}
			_ = proto.Unmarshal(data, m)
			if m.GetGameState() != nil {
				break
			}
		}
	}
}

func TestServesStaticAndAddsHooks(t *testing.T) {
	app := New(Config{
		Game:         nim.New,
		TickInterval: 10 * time.Millisecond,
		Static:       fstest.MapFS{"index.html": {Data: []byte("<title>game</title>")}},
	})
	defer app.Stop()
	srv := httptest.NewServer(app)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "<title>game</title>") {
		t.Fatalf("index: %d %q", resp.StatusCode, body)
	}
	if app.Games == nil || app.Lobby == nil {
		t.Fatal("managers not exposed")
	}
}

func TestWithoutStaticRootIsNotFound(t *testing.T) {
	app := New(Config{Game: nim.New})
	defer app.Stop()
	srv := httptest.NewServer(app)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("got %d", resp.StatusCode)
	}
}

// A game factory that panics fails the match once: both players get an
// error, are not queued again into the same failure, and the server keeps
// serving.
func TestPanickingFactoryFailsMatchOnce(t *testing.T) {
	var calls atomic.Int32
	app := New(Config{TickInterval: 10 * time.Millisecond, Game: func([]string) game.Game {
		calls.Add(1)
		panic("factory bug")
	}})
	defer app.Stop()
	srv := httptest.NewServer(app)
	defer srv.Close()

	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	queue, _ := proto.Marshal(&pb.Envelope{Payload: &pb.Envelope_Queue{Queue: &pb.QueueRequest{}}})
	var conns []*websocket.Conn
	for i := 0; i < 2; i++ {
		c, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := c.WriteMessage(websocket.BinaryMessage, queue); err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	for _, c := range conns {
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		for {
			_, data, err := c.ReadMessage()
			if err != nil {
				t.Fatalf("waiting for the game error: %v", err)
			}
			m := &pb.Envelope{}
			_ = proto.Unmarshal(data, m)
			if m.GetError().GetCode() == game.CodeGameFailed {
				break
			}
		}
	}
	// Give the matchmaker many ticks to (wrongly) try the pair again.
	time.Sleep(200 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("factory called %d times, want 1 (failed players must not be requeued)", n)
	}
	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}
