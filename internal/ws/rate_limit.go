package ws

import "time"

// RateLimit is a token bucket: Burst messages at once, refilled at Rate per
// second. A zero Rate means no limit.
type RateLimit struct {
	Rate  float64
	Burst int
}

// Default inbound limits per connection. Chat and room joins are tight,
// since each one fans out to the whole room (a join carries the player's
// name); the limit on all messages only stops floods.
var (
	DefaultChatLimit    = RateLimit{Rate: 1, Burst: 5}
	DefaultJoinLimit    = RateLimit{Rate: 0.5, Burst: 3}
	DefaultMessageLimit = RateLimit{Rate: 20, Burst: 40}
)

// bucket is one connection's token bucket. Only the connection's reader
// goroutine uses it, so it needs no lock.
type bucket struct {
	limit  RateLimit
	tokens float64
	last   time.Time
}

func newBucket(l RateLimit) *bucket {
	return &bucket{limit: l, tokens: float64(l.Burst)}
}

// allow takes a token if one is left at now.
func (b *bucket) allow(now time.Time) bool {
	if b.limit.Rate <= 0 {
		return true
	}
	if !b.last.IsZero() {
		b.tokens = min(float64(b.limit.Burst), b.tokens+now.Sub(b.last).Seconds()*b.limit.Rate)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
