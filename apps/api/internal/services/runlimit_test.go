package services

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agently/api/internal/domain"
)

func TestRunLimiter(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	l := NewRunLimiter(2, func() time.Time { return now })

	for i := 0; i < 2; i++ {
		if err := l.Take("a"); err != nil {
			t.Fatalf("launch %d refused: %v", i, err)
		}
	}
	err := l.Take("a")
	var de *domain.DomainError
	if !errors.As(err, &de) || de.Code != domain.CodeRateLimited {
		t.Fatalf("third launch: got %v, want rate limited", err)
	}
	if !strings.Contains(de.Message, "Try again in 24h") {
		t.Fatalf("message should say when to retry: %q", de.Message)
	}

	if err := l.Take("b"); err != nil {
		t.Fatalf("another client must have its own allowance: %v", err)
	}

	now = now.Add(runLimitWindow + time.Second)
	if err := l.Take("a"); err != nil {
		t.Fatalf("allowance should return after the window: %v", err)
	}
}

func TestRunLimiterRefund(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	l := NewRunLimiter(1, func() time.Time { return now })

	if err := l.Take("a"); err != nil {
		t.Fatal(err)
	}
	l.Refund("a")
	if err := l.Take("a"); err != nil {
		t.Fatalf("a refunded launch must not count: %v", err)
	}
}

func TestRunLimiterDisabled(t *testing.T) {
	l := NewRunLimiter(0, time.Now)
	for i := 0; i < 5; i++ {
		if err := l.Take("a"); err != nil {
			t.Fatalf("limit 0 must allow everything: %v", err)
		}
	}
	l.Refund("a")
}

func TestRunLimiterSweepForgetsIdleClients(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	l := NewRunLimiter(1, func() time.Time { return now })
	_ = l.Take("idle")

	now = now.Add(runLimitWindow + runLimitSweepEvery + time.Second)
	_ = l.Take("fresh")
	if _, ok := l.hits["idle"]; ok {
		t.Fatal("idle client should have been swept")
	}
}

func TestRunLimitFromEnv(t *testing.T) {
	for _, c := range []struct {
		value string
		want  int
	}{
		{"", defaultRunLimitPerDay},
		{"junk", defaultRunLimitPerDay},
		{"-1", defaultRunLimitPerDay},
		{"0", 0},
		{" 5 ", 5},
	} {
		t.Setenv("CLIENT_RUN_LIMIT_PER_DAY", c.value)
		if got := runLimitFromEnv(); got != c.want {
			t.Errorf("CLIENT_RUN_LIMIT_PER_DAY=%q: got %d, want %d", c.value, got, c.want)
		}
	}
}
