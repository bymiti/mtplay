package matchmaking

import (
	"sync"
	"time"

	"github.com/tiennm99/260404/internal/player"
	"github.com/tiennm99/260404/pkg/pb"
)

const (
	initialRange    = 100  // starting ELO range for matching
	rangeExpansion  = 50   // ELO range expands by this every tick
	maxRange        = 500  // maximum ELO range
	tickInterval    = 2 * time.Second
	playersPerMatch = 2
)

// entry represents a queued player.
type entry struct {
	player   *player.Player
	elo      int32
	queuedAt time.Time
}

// Matchmaker runs ELO-based matchmaking with expanding range.
type Matchmaker struct {
	queue   map[string]*entry
	mu      sync.Mutex
	onMatch func(players []*player.Player, sessionID string)
	stop    chan struct{}
	counter int
}

// New creates a matchmaker. onMatch is called when a match is found.
func New(onMatch func(players []*player.Player, sessionID string)) *Matchmaker {
	return &Matchmaker{
		queue:   make(map[string]*entry),
		onMatch: onMatch,
		stop:    make(chan struct{}),
	}
}

// Start begins the matchmaking loop.
func (m *Matchmaker) Start() {
	go m.loop()
}

// Stop halts the matchmaking loop.
func (m *Matchmaker) Stop() {
	close(m.stop)
}

// Enqueue adds a player to the matchmaking queue.
func (m *Matchmaker) Enqueue(p *player.Player, elo int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queue[p.ID] = &entry{player: p, elo: elo, queuedAt: time.Now()}
}

// Dequeue removes a player from the matchmaking queue.
func (m *Matchmaker) Dequeue(playerID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.queue, playerID)
}

func (m *Matchmaker) loop() {
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.tick()
		}
	}
}

func (m *Matchmaker) tick() {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	matched := make(map[string]bool)

	// Try to find pairs.
	ids := make([]string, 0, len(m.queue))
	for id := range m.queue {
		ids = append(ids, id)
	}

	for i := 0; i < len(ids); i++ {
		if matched[ids[i]] {
			continue
		}
		e1 := m.queue[ids[i]]
		waitDuration := now.Sub(e1.queuedAt)
		eloRange := int32(initialRange) + int32(waitDuration/tickInterval)*int32(rangeExpansion)
		if eloRange > maxRange {
			eloRange = maxRange
		}

		for j := i + 1; j < len(ids); j++ {
			if matched[ids[j]] {
				continue
			}
			e2 := m.queue[ids[j]]
			diff := e1.elo - e2.elo
			if diff < 0 {
				diff = -diff
			}
			if diff <= eloRange {
				matched[ids[i]] = true
				matched[ids[j]] = true

				m.counter++
				sessionID := generateSessionID(m.counter)
				players := []*player.Player{e1.player, e2.player}

				// Notify players.
				infos := make([]*pb.PlayerInfo, len(players))
				for k, p := range players {
					infos[k] = p.Info()
				}
				matchMsg := &pb.Envelope{
					Payload: &pb.Envelope_MatchFound{
						MatchFound: &pb.MatchFound{
							SessionId: sessionID,
							Players:   infos,
						},
					},
				}
				for _, p := range players {
					_ = p.Send(matchMsg)
				}

				// Callback to create game session.
				go m.onMatch(players, sessionID)
				break
			}
		}
	}

	// Remove matched players from queue.
	for id := range matched {
		delete(m.queue, id)
	}
}

func generateSessionID(counter int) string {
	return "game-" + time.Now().Format("20060102-150405") + "-" + itoa(counter)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := make([]byte, 0, 10)
	for n > 0 {
		buf = append(buf, byte('0'+n%10))
		n /= 10
	}
	// reverse
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf)
}
