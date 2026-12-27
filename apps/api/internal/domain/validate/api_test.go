package validate

import (
	"strings"
	"testing"
)

func TestParseCreateWorkflowInput_RunAfterAndNoRecurringSchedule(t *testing.T) {
	in, err := ParseCreateWorkflowInput(map[string]any{
		"prompt":   "Summarize Hacker News",
		"runAfter": " 1h ",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if in.RunAfter != "1h" {
		t.Fatalf("RunAfter = %q, want 1h", in.RunAfter)
	}

	// Null or empty legacy schedule field is tolerated as a no-op.
	if _, err := ParseCreateWorkflowInput(map[string]any{
		"prompt":   "Summarize Hacker News",
		"schedule": nil,
	}); err != nil {
		t.Fatalf("null schedule should be allowed, got: %v", err)
	}
	if _, err := ParseCreateWorkflowInput(map[string]any{
		"prompt":   "Summarize Hacker News",
		"schedule": "",
	}); err != nil {
		t.Fatalf("empty schedule should be allowed, got: %v", err)
	}

	// Non-empty recurring schedule on create must be rejected.
	_, err = ParseCreateWorkflowInput(map[string]any{
		"prompt":   "Summarize Hacker News",
		"schedule": "daily 09:00",
	})
	ve, ok := err.(*ValidationError)
	if !ok || len(ve.Errors) == 0 {
		t.Fatalf("expected *ValidationError for non-empty schedule, got: %T %v", err, err)
	}
	if ve.Errors[0].Path != "schedule" || !strings.Contains(ve.Errors[0].Message, "runAfter") {
		t.Fatalf("expected schedule error mentioning runAfter, got: %+v", ve.Errors)
	}
}
