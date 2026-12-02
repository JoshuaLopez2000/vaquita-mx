package assistant

import (
	"sync"
	"time"
)

const DefaultRateWindow = time.Minute

// RateLimiter enforces a bounded per-user sliding window in memory.
type RateLimiter struct {
	mu          sync.Mutex
	maxRequests int
	window      time.Duration
	now         func() time.Time
	hits        map[string][]time.Time
	calls       int
}

func NewRateLimiter(maxRequests int, window time.Duration) *RateLimiter {
	if maxRequests <= 0 {
		maxRequests = 15
	}
	if window <= 0 {
		window = DefaultRateWindow
	}
	return &RateLimiter{
		maxRequests: maxRequests,
		window:      window,
		now:         time.Now,
		hits:        make(map[string][]time.Time),
	}
}

func (l *RateLimiter) Allow(userID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	cutoff := now.Add(-l.window)

	l.calls++
	if l.calls%128 == 0 {
		for key, stamps := range l.hits {
			kept := filterRecent(stamps, cutoff)
			if len(kept) == 0 {
				delete(l.hits, key)
			} else {
				l.hits[key] = kept
			}
		}
	}

	recent := filterRecent(l.hits[userID], cutoff)
	if len(recent) >= l.maxRequests {
		l.hits[userID] = recent
		return false
	}
	l.hits[userID] = append(recent, now)
	return true
}

func filterRecent(stamps []time.Time, cutoff time.Time) []time.Time {
	idx := 0
	for idx < len(stamps) && !stamps[idx].After(cutoff) {
		idx++
	}
	if idx == 0 {
		return stamps
	}
	out := make([]time.Time, len(stamps)-idx)
	copy(out, stamps[idx:])
	return out
}
