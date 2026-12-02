// Package matchmaking pairs queued players by server-side Elo rating.
package matchmaking

import (
	"log"
	"runtime/debug"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/tiennm99dev/mtplay/internal/player"
)

const (
	initialRange   = 100 // starting Elo range for matching
	rangeExpansion = 50  // range grows by this for each tick waited
	maxRange       = 500 // range never grows beyond this
	// DefaultTickInterval is how often the queue is scanned.
	DefaultTickInterval = 2 * time.Second
)

// MatchFunc starts a game for matched players, listed in turn order. It runs
// on the matchmaker goroutine with the queue locked, so it must not block or
// call back into the Matchmaker. If it returns an error, the players that
// are still connected go back into the queue with their original wait time.
// If it panics, the panic is logged, the pair is dropped from the queue and
// matchmaking carries on.
type MatchFunc func(players []*player.Player, sessionID string) error

// entry represents a queued player.
type entry struct {
	player   *player.Player
	elo      int32
	queuedAt time.Time
}

// Config configures a Matchmaker.
type Config struct {
	// OnMatch starts a game for each pair. Required.
	OnMatch MatchFunc
	// Interval is how often the queue is scanned; DefaultTickInterval when
	// not positive.
	Interval time.Duration
	// InGame, when set, reports players already in a game. They are dropped
	// from the queue instead of being matched again.
	InGame func(playerID string) bool
}

// Matchmaker runs Elo-based matchmaking with a range that widens the longer
// a player waits.
type Matchmaker struct {
	onMatch  MatchFunc
	inGame   func(playerID string) bool
	interval time.Duration
	stop     chan struct{}
	stopOnce sync.Once

	mu      sync.Mutex
	queue   map[string]*entry
	counter int
}

// New creates a matchmaker.
func New(cfg Config) *Matchmaker {
	interval := cfg.Interval
	if interval <= 0 {
		interval = DefaultTickInterval
	}
	inGame := cfg.InGame
	if inGame == nil {
		inGame = func(string) bool { return false }
	}
	return &Matchmaker{
		onMatch:  cfg.OnMatch,
		inGame:   inGame,
		interval: interval,
		queue:    make(map[string]*entry),
		stop:     make(chan struct{}),
	}
}

// Start begins the matchmaking loop.
func (m *Matchmaker) Start() {
	go m.loop()
}

// Stop halts the matchmaking loop. Safe to call more than once.
func (m *Matchmaker) Stop() {
	m.stopOnce.Do(func() { close(m.stop) })
}

// Enqueue adds a player to the queue at their current server-side rating.
// Queueing again while already queued keeps the original wait time.
func (m *Matchmaker) Enqueue(p *player.Player) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.queue[p.ID]; ok {
		e.elo = p.Elo()
		return
	}
	m.queue[p.ID] = &entry{player: p, elo: p.Elo(), queuedAt: time.Now()}
}

// Dequeue removes a player from the queue and reports whether they were in it.
func (m *Matchmaker) Dequeue(playerID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.queue[playerID]
	delete(m.queue, playerID)
	return ok
}

// Len returns the number of queued players.
func (m *Matchmaker) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.queue)
}

func (m *Matchmaker) loop() {
	ticker := time.NewTicker(m.interval)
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

// rangeFor returns how far from its rating an entry accepts an opponent.
func (m *Matchmaker) rangeFor(e *entry, now time.Time) int64 {
	r := int64(initialRange) + int64(now.Sub(e.queuedAt)/m.interval)*rangeExpansion
	if r > maxRange {
		r = maxRange
	}
	return r
}

// tick pairs players. Entries are visited longest-waiting first (ties by
// ID), and each takes the closest-rated opponent that is within the wider
// of the two players' ranges, so the result never depends on map order.
func (m *Matchmaker) tick() {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	entries := make([]*entry, 0, len(m.queue))
	for _, e := range m.queue {
		if e.player.Closed() || m.inGame(e.player.ID) {
			delete(m.queue, e.player.ID)
			continue
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].queuedAt.Equal(entries[j].queuedAt) {
			return entries[i].queuedAt.Before(entries[j].queuedAt)
		}
		return entries[i].player.ID < entries[j].player.ID
	})

	matched := make(map[string]bool)
	for i, e1 := range entries {
		if matched[e1.player.ID] {
			continue
		}
		best := -1
		var bestDiff int64
		for j, e2 := range entries {
			if j == i || matched[e2.player.ID] {
				continue
			}
			diff := int64(e1.elo) - int64(e2.elo)
			if diff < 0 {
				diff = -diff
			}
			limit := max(m.rangeFor(e1, now), m.rangeFor(e2, now))
			if diff <= limit && (best < 0 || diff < bestDiff) {
				best, bestDiff = j, diff
			}
		}
		if best < 0 {
			continue
		}
		e2 := entries[best]
		matched[e1.player.ID] = true
		matched[e2.player.ID] = true
		delete(m.queue, e1.player.ID)
		delete(m.queue, e2.player.ID)

		m.counter++
		players := []*player.Player{e1.player, e2.player}
		panicked, err := m.callOnMatch(players, generateSessionID(m.counter))
		if !panicked && err != nil {
			for _, e := range []*entry{e1, e2} {
				if !e.player.Closed() {
					m.queue[e.player.ID] = e
				}
			}
		}
	}
}

// callOnMatch runs onMatch and reports whether it panicked. A panicking
// match is not requeued, since it would most likely panic again.
func (m *Matchmaker) callOnMatch(players []*player.Player, sessionID string) (panicked bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("matchmaker: match %s panicked: %v\n%s", sessionID, r, debug.Stack())
			panicked = true
		}
	}()
	return false, m.onMatch(players, sessionID)
}

func generateSessionID(counter int) string {
	return "game-" + time.Now().Format("20060102-150405") + "-" + strconv.Itoa(counter)
}
