package handler

import (
	"net/http"
	"testing"
)

func TestCreateWorkflow_RejectsRecurringScheduleAndInvalidRunAfter(t *testing.T) {
	_, h := intelServer(t)

	// Recurring schedule field on create is rejected at validation (422).
	rec, _ := call(t, h, http.MethodPost, "/api/workflows", map[string]any{
		"prompt":   "Summarize news",
		"schedule": "daily 09:00",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create with schedule: status %d, want 422 (%s)", rec.Code, rec.Body.String())
	}

	// Recurring syntax passed into runAfter is rejected before compiling (400).
	rec, _ = call(t, h, http.MethodPost, "/api/workflows", map[string]any{
		"prompt":   "Summarize news",
		"runAfter": "daily 09:00",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("create with recurring runAfter: status %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
}
