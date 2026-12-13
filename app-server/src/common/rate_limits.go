// Limit: the rate limits: how many times a key may do one thing in
// a minute. Counted in memory, a window at a time; a restart forgets them,
// which costs nothing a minute does not.

package common

import (
	"net/netip"
	"sync"
	"time"
)

// Limit is one counter: at most Most calls a key in each Period.
type Limit struct {
	Most   int
	Period time.Duration

	mu      sync.Mutex
	windows map[string]*window
	swept   time.Time
	Now     func() time.Time
}

type window struct {
	start time.Time
	n     int
}

// Limits is every limit the app server keeps.
type Limits struct {
	LinkEmail, LinkIP, CodeIP, CodeEmail, JoinIP *Limit
	// RegisterIP is an agent's client registering itself.
	RegisterIP *Limit
	// JoinMiss is every six-digit code not found, from anywhere, counted as
	// one: a temporary code lives fifteen minutes, so many addresses at 30 a
	// minute each could otherwise try all 900 000. Once spent, every six-digit
	// code is refused for the rest of the minute, found or not, so a refusal
	// tells nothing. Nine-digit codes, nine hundred million of them, are left
	// to the per-address limit.
	JoinMiss *Limit
	// Hashing is every password hashed or checked, from anywhere, counted as
	// one. Each takes 64 MiB while it runs, so a hundred at once end the app
	// server; counted by address or account, enough of either still reach
	// that.
	Hashing *Limit
}

// Defaults are the limits an app server runs with.
func Defaults() *Limits {
	return &Limits{
		LinkEmail:  NewLimit(4, time.Minute),
		LinkIP:     NewLimit(20, time.Minute),
		CodeIP:     NewLimit(4, time.Minute),
		CodeEmail:  NewLimit(4, time.Minute),
		JoinIP:     NewLimit(30, time.Minute),
		RegisterIP: NewLimit(10, time.Minute),
		JoinMiss:   NewLimit(300, time.Minute),
		Hashing:    NewLimit(20, time.Minute),
	}
}

// NewLimit is a limit of most calls a key in each period.
func NewLimit(most int, period time.Duration) *Limit {
	return &Limit{Most: most, Period: period, windows: map[string]*window{}, Now: time.Now}
}

// MostKeys is how many keys one limit counts at once. Past it a new key is
// refused until the oldest windows end: the counters stay a few megabytes
// whatever arrives.
const MostKeys = 100_000

// ErrTooMany is the refusal once a limit is crossed.
var ErrTooMany = RateLimited(60)

// Take counts one call for key, refusing it past the limit.
func (l *Limit) Take(key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	// Windows that have ended go once a period, so keys nobody uses again
	// are not kept, and at once when the counters are full.
	w := l.windows[key]
	if now.Sub(l.swept) >= l.Period || (w == nil && len(l.windows) >= MostKeys) {
		for k, w := range l.windows {
			if now.Sub(w.start) >= l.Period {
				delete(l.windows, k)
			}
		}
		l.swept = now
		w = l.windows[key]
	}
	if w == nil && len(l.windows) >= MostKeys {
		return ErrTooMany
	}
	if w == nil || now.Sub(w.start) >= l.Period {
		w = &window{start: now}
		l.windows[key] = w
	}
	if w.n >= l.Most {
		return ErrTooMany
	}
	w.n++
	return nil
}

// Spent is whether key has no call left in its window, without counting one.
func (l *Limit) Spent(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.windows[key]
	return w != nil && l.Now().Sub(w.start) < l.Period && w.n >= l.Most
}

// Network is what a caller's address is counted as: an IPv4 address itself,
// and an IPv6 address by its /64, which is one subscriber's and hands them
// more addresses than any limit could count one by one.
func Network(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if a = a.Unmap(); !a.Is6() {
		return a.String()
	}
	p, _ := a.Prefix(64)
	return p.String()
}

// Windows is how many keys are held.
func (l *Limit) Windows() int { return len(l.windows) }
