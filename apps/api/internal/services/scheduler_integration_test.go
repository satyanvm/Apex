package services

import (
	"testing"
	"time"

	"github.com/agently/api/internal/domain"
	"github.com/agently/api/internal/domain/validate"
	"github.com/agently/api/internal/platform"
)

// TestScheduler_FiresOnceAndIsIdempotent drives the whole Phase-1 path on the
// in-memory platform: a scheduled workflow launches when 09:00 has passed, and a
// second tick (simulating a restart or the next 30s) does NOT double-fire. Prompt
// compilation is tested separately because it now requires a real OpenAI call.
func TestScheduler_FiresOnceAndIsIdempotent(t *testing.T) {
	// Freeze the write clock so launched runs get a deterministic QueuedAt that the
	// idempotency check (QueuedAt >= fireAt) can reason about.
	clock := platform.FixedClock("2026-06-20T09:30:00Z")
	plat := NewPlatform(Options{Clock: clock})

	wf, ok := plat.Repos.Workflows.GetBySlug("ai-digest")
	if !ok {
		t.Fatal("seed workflow missing")
	}
	schedule := "daily 09:00"
	trigger := domain.TriggerSchedule
	wf.Schedule = &schedule
	wf.Trigger = trigger
	wf.DefaultInput = map[string]any{"email": "satyanvm7@gmail.com"}
	wf.ID = domain.NewWorkflowId()
	wf.Slug = "scheduled-ai-digest"
	plat.Repos.Workflows.Insert(wf)

	sched := plat.NewScheduler("UTC")
	now := time.Date(2026, 6, 20, 9, 30, 0, 0, time.UTC) // past today's 09:00 slot

	sched.Tick(now)
	if n := len(plat.Repos.Runs.ListByWorkflow(wf.ID)); n != 1 {
		t.Fatalf("after first tick: %d runs, want 1", n)
	}

	// Second tick same day → idempotent (this is the restart-safety guarantee).
	sched.Tick(now)
	if n := len(plat.Repos.Runs.ListByWorkflow(wf.ID)); n != 1 {
		t.Fatalf("after second tick: %d runs, want 1 (no double-fire)", n)
	}

	// Before 09:00 it must NOT fire (a fresh workflow, evaluated at 08:00).
	wf2 := wf
	wf2.ID = domain.NewWorkflowId()
	wf2.Slug = "ai-digest-later"
	wf2.Name = "AI Digest Later"
	wf2.DefaultInput = map[string]any{"email": "a@b.com"}
	plat.Repos.Workflows.Insert(wf2)
	sched.Tick(time.Date(2026, 6, 20, 8, 0, 0, 0, time.UTC))
	if n := len(plat.Repos.Runs.ListByWorkflow(wf2.ID)); n != 0 {
		t.Fatalf("pre-09:00 tick fired %d runs, want 0", n)
	}
}

// TestScheduler_OneShotDelayFiresOnceAndClears verifies that a workflow created
// with a one-shot delay stays trigger=manual with schedule=nil, fires once at
// runOnceAt, clears runOnceAt, and never double-fires or recurs.
func TestScheduler_OneShotDelayFiresOnceAndClears(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("MOONSHOT_API_KEY", "test-key")
	clock := platform.FixedClock("2026-06-20T09:00:00Z")
	plat := NewPlatform(Options{Clock: clock})

	const prompt = "test-oneshot-delay-unique-prompt"
	planCache.Lock()
	planCache.m[prompt+"\x00\x00"] = cachedPlan{
		plan: 			Plan{
		Name:        "One Shot Research",
		Description: "Run once later",
		Tags:        []string{"prompt"},
		Schedule:    nil,
		Nodes: []domain.GraphNode{
			{Key: "start", Type: "trigger.manual", Name: "Start", Config: map[string]any{}},
			{Key: "out", Type: "output.report", Name: "Report", DependsOn: []string{"start"}, Config: map[string]any{"title": "Done"}},
		},
		DefaultInput: map[string]any{},
		},
		expiryTime:		time.Now().Add(planCacheTTL),
	}
	planCache.Unlock()
	t.Cleanup(func() {
		planCache.Lock()
		delete(planCache.m, prompt+"\x00\x00")
		planCache.Unlock()
	})

	// Reject recurring syntax in runAfter before compiling.
	if _, err := plat.Workflows.Create(validate.CreateWorkflowInput{
		Prompt:   prompt,
		RunAfter: "daily 09:00",
	}); err == nil {
		t.Fatal("expected recurring schedule in runAfter to be rejected")
	}

	summary, err := plat.Workflows.Create(validate.CreateWorkflowInput{
		Prompt:   prompt,
		RunAfter: "1h",
	})
	if err != nil {
		t.Fatalf("create with runAfter: %v", err)
	}
	if summary.Trigger != domain.TriggerManual {
		t.Fatalf("trigger = %s, want manual", summary.Trigger)
	}
	if summary.Schedule != nil {
		t.Fatalf("schedule = %v, want nil on manual workflow", *summary.Schedule)
	}
	if summary.RunOnceAt == nil || string(*summary.RunOnceAt) != "2026-06-20T10:00:00Z" {
		t.Fatalf("runOnceAt = %v, want 2026-06-20T10:00:00Z", summary.RunOnceAt)
	}

	sched := plat.NewScheduler("UTC")
	// Before due time: 0 runs, runOnceAt still pending.
	sched.Tick(time.Date(2026, 6, 20, 9, 59, 0, 0, time.UTC))
	if n := len(plat.Repos.Runs.ListByWorkflow(summary.ID)); n != 0 {
		t.Fatalf("before due time: %d runs, want 0", n)
	}

	// At due time: fires once and clears runOnceAt.
	sched.Tick(time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC))
	if n := len(plat.Repos.Runs.ListByWorkflow(summary.ID)); n != 1 {
		t.Fatalf("at due time: %d runs, want 1", n)
	}
	wf, _ := plat.Repos.Workflows.GetByID(summary.ID)
	if wf.RunOnceAt != nil {
		t.Fatalf("runOnceAt was not cleared after firing: %v", *wf.RunOnceAt)
	}
	if wf.Trigger != domain.TriggerManual || wf.Schedule != nil {
		t.Fatalf("workflow trigger/schedule mutated: trigger=%s schedule=%v", wf.Trigger, wf.Schedule)
	}

	// Subsequent ticks and next day must NOT fire again.
	sched.Tick(time.Date(2026, 6, 20, 10, 1, 0, 0, time.UTC))
	sched.Tick(time.Date(2026, 6, 21, 10, 0, 0, 0, time.UTC))
	if n := len(plat.Repos.Runs.ListByWorkflow(summary.ID)); n != 1 {
		t.Fatalf("after subsequent ticks: %d runs, want 1", n)
	}
}

// TestWorkflowCreate_RecurringComesFromModel verifies that when the planner
// emits trigger.schedule + schedule, Create preserves it as model-owned and
// keeps one-shot runAfter separate.
func TestWorkflowCreate_RecurringComesFromModel(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("MOONSHOT_API_KEY", "test-key")
	clock := platform.FixedClock("2026-06-20T09:00:00Z")
	plat := NewPlatform(Options{Clock: clock})

	const prompt = "test-recurring-model-owned-prompt"
	cadence := "daily 09:00"
	planCache.Lock()
	
	planCache.m[prompt+"\x00\x00"] = cachedPlan{
		plan:			Plan{
			Name:        "Morning Brief",
			Description: "Daily digest",
			Tags:        []string{"prompt"},
			Schedule:    &cadence,
			Nodes: []domain.GraphNode{
				{
					Key:    "start",
					Type:   "trigger.schedule",
					Name:   "Every morning",
					Config: map[string]any{"cron": cadence},
				},
				{
					Key:       "out",
					Type:      "output.report",
					Name:      "Report",
					DependsOn: []string{"start"},
					Config:    map[string]any{"title": "Brief"},
				},
			},
			DefaultInput: map[string]any{},
		},
		expiryTime: time.Now().Add(planCacheTTL),
	}

	planCache.Unlock()
	t.Cleanup(func() {
		planCache.Lock()
		delete(planCache.m, prompt+"\x00\x00")
		planCache.Unlock()
	})

	summary, err := plat.Workflows.Create(validate.CreateWorkflowInput{
		Prompt:   prompt,
		RunAfter: "15m",
	})
	if err != nil {
		t.Fatalf("create recurring workflow: %v", err)
	}
	if summary.Trigger != domain.TriggerSchedule {
		t.Fatalf("trigger = %s, want schedule", summary.Trigger)
	}
	if summary.Schedule == nil || *summary.Schedule != cadence {
		t.Fatalf("schedule = %v, want %q", summary.Schedule, cadence)
	}
	if summary.RunOnceAt == nil || string(*summary.RunOnceAt) != "2026-06-20T09:15:00Z" {
		t.Fatalf("runOnceAt = %v, want 2026-06-20T09:15:00Z", summary.RunOnceAt)
	}
}
