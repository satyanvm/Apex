package services

import (
	"testing"
	"time"
)

func TestDueAt(t *testing.T) {
	loc := time.UTC
	// "now" = 2026-06-20 10:15 UTC
	now := time.Date(2026, 6, 20, 10, 15, 0, 0, loc)

	// daily 09:00 has passed today → due, fire at today 09:00.
	fire, ok := dueAt("daily 09:00", now, loc)
	if !ok || !fire.Equal(time.Date(2026, 6, 20, 9, 0, 0, 0, loc)) {
		t.Errorf("daily 09:00 @10:15: ok=%v fire=%v, want due @09:00", ok, fire)
	}

	// daily 11:00 is still in the future today → not due yet.
	if _, ok := dueAt("daily 11:00", now, loc); ok {
		t.Errorf("daily 11:00 @10:15 should NOT be due yet")
	}

	// hourly → always due, fire at top of current hour (10:00).
	fire, ok = dueAt("hourly", now, loc)
	if !ok || !fire.Equal(time.Date(2026, 6, 20, 10, 0, 0, 0, loc)) {
		t.Errorf("hourly @10:15: ok=%v fire=%v, want @10:00", ok, fire)
	}

	// garbage schedule → not parseable.
	if _, ok := dueAt("whenever", now, loc); ok {
		t.Errorf("unparseable schedule should not be due")
	}
}
