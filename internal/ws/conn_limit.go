package ws

import (
	"net"
	"net/http"
	"strings"
	"sync"
)

// Default caps on open connections. Rate limits are per connection, so
// without these caps a client could multiply its budget by opening more
// sockets.
const (
	DefaultMaxConns      = 1024
	DefaultMaxConnsPerIP = 32
)

const (
	reasonServerFull = "server connection limit reached"
	reasonIPFull     = "too many connections from this address"
)

// connLimiter counts open connections, in total and per client IP.
type connLimiter struct {
	mu       sync.Mutex
	maxTotal int // 0 means no limit
	maxPerIP int // 0 means no limit
	ipHeader string
	total    int
	perIP    map[string]int
}

func newConnLimiter() *connLimiter {
	return &connLimiter{
		maxTotal: DefaultMaxConns,
		maxPerIP: DefaultMaxConnsPerIP,
		perIP:    make(map[string]int),
	}
}

// clientIP returns the key a request counts against: the last entry of the
// configured header when it is set and present, else the peer address.
func (l *connLimiter) clientIP(r *http.Request) string {
	if l.ipHeader != "" {
		if v := r.Header.Get(l.ipHeader); v != "" {
			parts := strings.Split(v, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// acquire counts a new connection from ip. It returns false, counting
// nothing, when a cap is reached; reason then names the cap.
func (l *connLimiter) acquire(ip string) (ok bool, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.maxTotal > 0 && l.total >= l.maxTotal {
		return false, reasonServerFull
	}
	if l.maxPerIP > 0 && l.perIP[ip] >= l.maxPerIP {
		return false, reasonIPFull
	}
	l.total++
	l.perIP[ip]++
	return true, ""
}

// release undoes one successful acquire for ip.
func (l *connLimiter) release(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.total--
	if l.perIP[ip]--; l.perIP[ip] <= 0 {
		delete(l.perIP, ip)
	}
}
