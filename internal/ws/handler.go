// Package ws accepts WebSocket clients and routes their protobuf messages to
// the lobby, matchmaker and game sessions.
package ws

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"github.com/tiennm99dev/mtplay/internal/game"
	"github.com/tiennm99dev/mtplay/internal/lobby"
	"github.com/tiennm99dev/mtplay/internal/matchmaking"
	"github.com/tiennm99dev/mtplay/internal/player"
	"github.com/tiennm99dev/mtplay/pkg/pb"
	"google.golang.org/protobuf/proto"
)

const (
	// MaxMessageSize is the largest frame a client may send.
	MaxMessageSize = 16 << 10
	// MaxNameLen and MaxChatLen cap names and chat lines, in characters.
	MaxNameLen = 32
	MaxChatLen = 500
	// MaxRoomLen caps lobby room IDs, in characters.
	MaxRoomLen = 32
)

// Error codes sent in pb.Error.
const (
	CodeBadRequest = 400
	CodeForbidden  = 403
	CodeNotFound   = 404
	CodeConflict   = 409
	// CodeTooManyRequests answers a message over the connection's rate
	// limit; the message is dropped and the connection stays open.
	CodeTooManyRequests = 429
	// CodeInternal means the game's code failed (game.CodeGameFailed).
	CodeInternal = game.CodeGameFailed
)

// Handler manages WebSocket connections and routes messages.
type Handler struct {
	lobby      *lobby.Manager
	matchmaker *matchmaking.Matchmaker
	games      *game.Manager
	upgrader   websocket.Upgrader
	nextID     atomic.Int64
	pingPeriod time.Duration
	pongWait   time.Duration
	chatLimit  RateLimit
	joinLimit  RateLimit
	msgLimit   RateLimit
	conns      *connLimiter
}

// SetRateLimits changes the per-connection inbound limits: chat applies to
// ChatMessage, all to every message. A message over either limit gets an
// Error with CodeTooManyRequests, whose request_field names the dropped
// message's Envelope field, and is dropped. Call it before serving.
// The defaults are DefaultChatLimit and DefaultMessageLimit.
func (h *Handler) SetRateLimits(chat, all RateLimit) {
	h.chatLimit, h.msgLimit = chat, all
}

// SetJoinLimit changes the per-connection limit on JoinLobby. Each join
// tells the whole room the player's name, so it is kept as tight as chat. A
// join over it gets an Error with CodeTooManyRequests and is dropped. Call it
// before serving. The default is DefaultJoinLimit.
func (h *Handler) SetJoinLimit(l RateLimit) {
	h.joinLimit = l
}

// SetConnectionLimits caps open connections: total in all, and perIP from
// one client address. Zero or less means no cap. A connection over a cap is
// refused before the upgrade with 503 (total) or 429 (per address). Call it
// before serving. The defaults are DefaultMaxConns and DefaultMaxConnsPerIP.
func (h *Handler) SetConnectionLimits(total, perIP int) {
	h.conns.maxTotal, h.conns.maxPerIP = max(total, 0), max(perIP, 0)
}

// SetClientIPHeader names a request header, such as X-Real-IP, that holds
// the client's address; for a comma-separated list the last entry is used.
// Set it only behind a reverse proxy that sets or overwrites that header, or
// clients can spoof it. With no header (the default) the peer address is
// used, which behind a proxy is the proxy's, so every client shares one
// per-address cap. Call it before serving.
func (h *Handler) SetClientIPHeader(name string) {
	h.conns.ipHeader = strings.TrimSpace(name)
}

// SetKeepalive changes how often clients are pinged and how long a silent
// client stays connected; pongWait must exceed pingPeriod. Call it before
// serving. The defaults are player.DefaultPingPeriod and twice that.
func (h *Handler) SetKeepalive(pingPeriod, pongWait time.Duration) {
	h.pingPeriod, h.pongWait = pingPeriod, pongWait
}

// NewHandler creates a WebSocket handler. allowedOrigins lists extra
// browser origins (scheme://host[:port]) allowed to connect; same-origin
// pages and non-browser clients are always allowed. It adds a game
// manager OnGameOver hook so each player's room sees their new rating;
// hooks the game adds before or after keep running.
func NewHandler(
	lobby *lobby.Manager,
	matchmaker *matchmaking.Matchmaker,
	games *game.Manager,
	allowedOrigins []string,
) *Handler {
	h := &Handler{
		lobby:      lobby,
		matchmaker: matchmaker,
		games:      games,
		pingPeriod: player.DefaultPingPeriod,
		pongWait:   2 * player.DefaultPingPeriod,
		chatLimit:  DefaultChatLimit,
		joinLimit:  DefaultJoinLimit,
		msgLimit:   DefaultMessageLimit,
		conns:      newConnLimiter(),
	}
	h.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin:     originChecker(allowedOrigins),
	}
	games.OnGameOver(func(s *game.Session) {
		for _, p := range s.Players {
			lobby.Update(p)
		}
	})
	return h
}

// originChecker allows requests with no Origin header, same-origin
// requests, and the listed origins.
func originChecker(allowed []string) func(*http.Request) bool {
	set := make(map[string]bool, len(allowed))
	for _, o := range allowed {
		if o = strings.TrimRight(strings.TrimSpace(o), "/"); o != "" {
			set[strings.ToLower(o)] = true
		}
	}
	return func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		if set[strings.ToLower(origin)] {
			return true
		}
		u, err := url.Parse(origin)
		return err == nil && strings.EqualFold(u.Host, r.Host)
	}
}

// ServeHTTP upgrades the connection and runs the read loop.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ip := h.conns.clientIP(r)
	if ok, reason := h.conns.acquire(ip); !ok {
		log.Printf("ws connection refused for %s: %s", ip, reason)
		status := http.StatusTooManyRequests
		if reason == reasonServerFull {
			status = http.StatusServiceUnavailable
		}
		http.Error(w, reason, status)
		return
	}
	defer h.conns.release(ip)

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade error: %v", err)
		return
	}
	conn.SetReadLimit(MaxMessageSize)
	_ = conn.SetReadDeadline(time.Now().Add(h.pongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(h.pongWait))
	})

	id := strconv.FormatInt(h.nextID.Add(1), 10)
	p := player.NewWithPing(id, "player-"+id, player.DefaultElo, conn, h.pingPeriod)
	log.Printf("player connected: %s", p.ID)
	defer h.cleanup(p)

	_ = p.Send(&pb.Envelope{Payload: &pb.Envelope_Welcome{
		Welcome: &pb.Welcome{Player: p.Info()},
	}})
	h.readLoop(p, conn)
}

func (h *Handler) readLoop(p *player.Player, conn *websocket.Conn) {
	all, chat, join := newBucket(h.msgLimit), newBucket(h.chatLimit), newBucket(h.joinLimit)
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				log.Printf("read error player=%s: %v", p.ID, err)
			}
			return
		}
		// Any client message proves the peer is alive.
		now := time.Now()
		_ = conn.SetReadDeadline(now.Add(h.pongWait))

		// Every frame, malformed or not, is charged to the general limit
		// before it is decoded. A dropped frame is still decoded, only to
		// name the lost request in the 429.
		allowed := all.allow(now)
		var env pb.Envelope
		decodeErr := proto.Unmarshal(data, &env)
		if !allowed {
			if decodeErr != nil {
				env.Reset()
			}
			tooMany(p, &env, "too many messages; slow down")
			continue
		}
		if decodeErr != nil {
			_ = p.SendError(CodeBadRequest, "invalid message format")
			continue
		}
		if env.GetChat() != nil && !chat.allow(now) {
			tooMany(p, &env, "too many chat messages; slow down")
			continue
		}
		if env.GetJoinLobby() != nil && !join.allow(now) {
			tooMany(p, &env, "too many room joins; slow down")
			continue
		}
		h.route(p, &env)
	}
}

// payloadOneof is the Envelope's payload oneof.
var payloadOneof = (&pb.Envelope{}).ProtoReflect().Descriptor().Oneofs().ByName("payload")

// tooMany answers a dropped message with CodeTooManyRequests. The Error's
// request_field names the dropped message's Envelope field, so a client
// knows which request was lost (a dropped Queue means it is not queued).
func tooMany(p *player.Player, env *pb.Envelope, msg string) {
	var field int32
	if fd := env.ProtoReflect().WhichOneof(payloadOneof); fd != nil {
		field = int32(fd.Number())
	}
	_ = p.Send(&pb.Envelope{Payload: &pb.Envelope_Error{Error: &pb.Error{
		Code: CodeTooManyRequests, Message: msg, RequestField: field,
	}}})
}

func (h *Handler) route(p *player.Player, env *pb.Envelope) {
	switch msg := env.Payload.(type) {
	case *pb.Envelope_JoinLobby:
		room := strings.TrimSpace(msg.JoinLobby.GetRoomId())
		if utf8.RuneCountInString(room) > MaxRoomLen || strings.IndexFunc(room, unicode.IsControl) >= 0 {
			_ = p.SendError(CodeBadRequest, "room id must be at most "+strconv.Itoa(MaxRoomLen)+" characters, with no control characters")
			return
		}
		if name := cleanName(msg.JoinLobby.GetPlayerName()); name != "" {
			p.SetName(name)
		}
		h.lobby.Join(p, room)

	case *pb.Envelope_LeaveLobby:
		h.lobby.Leave(p)

	case *pb.Envelope_Chat:
		text := strings.TrimSpace(msg.Chat.GetText())
		if text == "" || utf8.RuneCountInString(text) > MaxChatLen {
			_ = p.SendError(CodeBadRequest, "chat must be 1-"+strconv.Itoa(MaxChatLen)+" characters")
			return
		}
		// Not being in a room is 404, not 409: clients read 409 while
		// queued as a refused queue request.
		if err := h.lobby.Broadcast(p, text); err != nil {
			_ = p.SendError(CodeNotFound, err.Error())
		}

	case *pb.Envelope_Queue:
		// The client's elo field is ignored: matching uses the server's
		// rating for this player.
		if h.games.GetByPlayer(p.ID) != nil {
			_ = p.SendError(CodeConflict, "already in a game session")
			return
		}
		h.matchmaker.Enqueue(p)

	case *pb.Envelope_CancelQueue:
		// A cancel that loses the race to a match is reported, not ignored.
		if !h.matchmaker.Dequeue(p.ID) && h.games.GetByPlayer(p.ID) != nil {
			_ = p.SendError(CodeConflict, "already matched")
		}

	case *pb.Envelope_GameAction:
		if err := h.games.Act(p.ID, msg.GameAction); err != nil {
			_ = p.SendError(actionErrorCode(err), err.Error())
		}

	case *pb.Envelope_Resign:
		if err := h.games.Resign(p.ID); err != nil {
			_ = p.SendError(actionErrorCode(err), err.Error())
		}

	default:
		_ = p.SendError(CodeBadRequest, "unknown message type")
	}
}

func actionErrorCode(err error) int32 {
	switch {
	case errors.Is(err, game.ErrNotInGame):
		return CodeNotFound
	case errors.Is(err, game.ErrNotYourTurn), errors.Is(err, game.ErrGameOver):
		return CodeForbidden
	default:
		return CodeBadRequest
	}
}

// cleanName trims a display name and caps its length.
func cleanName(name string) string {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > MaxNameLen {
		name = string([]rune(name)[:MaxNameLen])
	}
	return name
}

// cleanup runs once, on the reader goroutine, when the connection ends.
// Closing first makes the game manager and matchmaker see the player as
// gone, so a match picked concurrently is either refused or forfeited.
func (h *Handler) cleanup(p *player.Player) {
	p.Close()
	h.lobby.Leave(p)
	h.matchmaker.Dequeue(p.ID)
	h.games.Forfeit(p.ID)
	log.Printf("player disconnected: %s", p.ID)
}
