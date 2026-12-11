package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agently/api/internal/services"
)

func launch(t *testing.T, h http.Handler, slug, ip string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/workflows/"+slug+"/runs", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", ip)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestLaunchRunIsLimitedPerVisitor(t *testing.T) {
	t.Setenv("RUN_LIMIT_PER_DAY", "2")
	t.Setenv("RUN_CREDENTIAL_CHECK", "off")
	t.Setenv("AGENTLY_API_TOKEN", "")
	h := NewRouter(services.NewPlatform(services.Options{}))

	// A launch that never creates a run must not use up the allowance.
	if w := launch(t, h, "does-not-exist", "203.0.113.1"); w.Code != http.StatusNotFound {
		t.Fatalf("unknown workflow: got %d", w.Code)
	}
	for i := 0; i < 2; i++ {
		if w := launch(t, h, "ai-digest", "203.0.113.1"); w.Code != http.StatusCreated {
			t.Fatalf("launch %d: got %d: %s", i, w.Code, w.Body)
		}
	}

	w := launch(t, h, "ai-digest", "203.0.113.1")
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "Run limit reached") {
		t.Fatalf("over the limit: got %d: %s", w.Code, w.Body)
	}

	if w := launch(t, h, "ai-digest", "203.0.113.2"); w.Code != http.StatusCreated {
		t.Fatalf("another visitor: got %d: %s", w.Code, w.Body)
	}
}
