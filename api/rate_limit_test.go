package api

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicRateLimiterConcurrentRequests(t *testing.T) {
	limiter := newPublicRateLimiter()
	now := time.Unix(100, 0)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 240; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if limiter.allow("192.0.2.1", now, 60, time.Minute) {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := allowed.Load(); got != 60 {
		t.Fatalf("allowed %d concurrent requests, want 60", got)
	}
	if !limiter.allow("192.0.2.2", now, 60, time.Minute) {
		t.Fatal("independent IP should have its own quota")
	}
	if limiter.allow("192.0.2.1", now.Add(time.Minute-time.Nanosecond), 60, time.Minute) {
		t.Fatal("quota reset too early")
	}
	if !limiter.allow("192.0.2.1", now.Add(time.Minute), 60, time.Minute) {
		t.Fatal("quota should reset exactly at the window boundary")
	}
	if _, ok := limiter.entries["192.0.2.2"]; ok {
		t.Fatal("expired inactive entry was not pruned")
	}
}
