package identityhttp

import (
	"sync"
	"time"
)

// loginThrottle bounds credential guessing per username+client key: at most
// maxFailures failures inside the window refuse further attempts until the
// oldest failure ages out. State is process-local (single API instance
// topology); it is a guessing brake, not an account lockout.
type loginThrottle struct {
	mu        sync.Mutex
	failures  map[string][]time.Time
	now       func() time.Time
	window    time.Duration
	maxFailed int
}

func newLoginThrottle(now func() time.Time) *loginThrottle {
	return &loginThrottle{
		failures:  make(map[string][]time.Time),
		now:       now,
		window:    15 * time.Minute,
		maxFailed: 5,
	}
}

func (throttle *loginThrottle) pruneLocked(key string, now time.Time) []time.Time {
	cutoff := now.Add(-throttle.window)
	kept := throttle.failures[key][:0]
	for _, at := range throttle.failures[key] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(throttle.failures, key)
	} else {
		throttle.failures[key] = kept
	}
	return kept
}

// Allow reports whether an attempt may proceed, and if not, how long to wait.
func (throttle *loginThrottle) Allow(key string) (time.Duration, bool) {
	throttle.mu.Lock()
	defer throttle.mu.Unlock()
	now := throttle.now()
	kept := throttle.pruneLocked(key, now)
	if len(kept) < throttle.maxFailed {
		return 0, true
	}
	return kept[0].Add(throttle.window).Sub(now), false
}

// RecordFailure notes one failed credential attempt.
func (throttle *loginThrottle) RecordFailure(key string) {
	throttle.mu.Lock()
	defer throttle.mu.Unlock()
	if len(throttle.failures) > 8192 {
		throttle.failures = make(map[string][]time.Time)
	}
	now := throttle.now()
	throttle.failures[key] = append(throttle.pruneLocked(key, now), now)
}

// Clear forgets failures after a successful login.
func (throttle *loginThrottle) Clear(key string) {
	throttle.mu.Lock()
	defer throttle.mu.Unlock()
	delete(throttle.failures, key)
}
