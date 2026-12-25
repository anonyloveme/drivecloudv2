package api

import (
	"sync"
	"time"
)

type publicRateEntry struct {
	count       int
	windowStart time.Time
}

// publicRateLimiter serializes updates and periodically discards expired entries,
// ensuring concurrent requests cannot skip the quota and inactive IPs do not
// accumulate forever.
type publicRateLimiter struct {
	mu      sync.Mutex
	entries map[string]publicRateEntry
	cleaned time.Time
}

func newPublicRateLimiter() *publicRateLimiter {
	return &publicRateLimiter{entries: make(map[string]publicRateEntry)}
}

func (l *publicRateLimiter) allow(ip string, now time.Time, maxReq int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cleaned.IsZero() || now.Sub(l.cleaned) >= window {
		for key, entry := range l.entries {
			if now.Sub(entry.windowStart) >= window {
				delete(l.entries, key)
			}
		}
		l.cleaned = now
	}
	entry, exists := l.entries[ip]
	if !exists && len(l.entries) >= 20000 {
		return false
	}
	if !exists || now.Sub(entry.windowStart) >= window {
		entry = publicRateEntry{windowStart: now}
	}
	if entry.count >= maxReq {
		return false
	}
	entry.count++
	l.entries[ip] = entry
	return true
}
