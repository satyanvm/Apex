package services

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agently/api/internal/domain"
)

const (
	defaultRunLimitPerDay = 20
	runLimitWindow        = 24 * time.Hour
	runLimitSweepEvery    = time.Hour
)

// RunLimiter caps how many runs one client can launch in a rolling 24 hours. It
// only applies to launches made through the API: schedules and webhooks belong
// to a workflow that already exists and have no visitor to attribute them to.
//
// Counts live in memory, so an API restart resets them and they are not shared
// between API instances.
type RunLimiter struct {
	mu        sync.Mutex
	limit     int
	now       func() time.Time
	hits      map[string][]time.Time
	nextSweep time.Time
}

// NewRunLimiter builds a limiter allowing limit launches per client per window.
// A limit of 0 or less disables it.
func NewRunLimiter(limit int, now func() time.Time) *RunLimiter {
	return &RunLimiter{limit: limit, now: now, hits: map[string][]time.Time{}}
}

// runLimitFromEnv reads CLIENT_RUN_LIMIT_PER_DAY. Unset or unparsable falls back to the
// default rather than removing the cap; 0 turns the limit off.
func runLimitFromEnv() int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CLIENT_RUN_LIMIT_PER_DAY")))
	if err != nil || n < 0 {
		return defaultRunLimitPerDay
	}
	return n
}

// Take spends one of client's launches, or returns a rate-limited error saying
// when the next one frees up.
func (l *RunLimiter) Take(client string) error {
	if l.limit <= 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.sweep(now)
	live := liveHits(l.hits[client], now)
	if len(live) >= l.limit {
		l.hits[client] = live
		wait := live[0].Add(runLimitWindow).Sub(now).Truncate(time.Minute) + time.Minute
		return &domain.DomainError{
			Code: domain.CodeRateLimited,
			Message: fmt.Sprintf("Run limit reached: %d runs per 24 hours. Try again in %s.",
				l.limit, strings.TrimSuffix(wait.String(), "0s")),
		}
	}
	l.hits[client] = append(live, now)
	return nil
}

// Refund gives back the launch from the latest Take, for a launch that was
// refused before a run existed (for example, an account still needs connecting).
func (l *RunLimiter) Refund(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if hits := l.hits[client]; len(hits) > 0 {
		l.hits[client] = hits[:len(hits)-1]
	}
}

// liveHits drops launches that have aged out of the window. Hits are in time
// order, so everything after the first live one is live too.
func liveHits(hits []time.Time, now time.Time) []time.Time {
	cutoff := now.Add(-runLimitWindow)
	for i, at := range hits {
		if at.After(cutoff) {
			return hits[i:]
		}
	}
	return nil
}

// sweep forgets clients with no live launches, so the map tracks recent visitors
// rather than every address ever seen. The caller holds the lock.
func (l *RunLimiter) sweep(now time.Time) {
	if now.Before(l.nextSweep) {
		return
	}
	l.nextSweep = now.Add(runLimitSweepEvery)
	for client, hits := range l.hits {
		if len(liveHits(hits, now)) == 0 {
			delete(l.hits, client)
		}
	}
}
