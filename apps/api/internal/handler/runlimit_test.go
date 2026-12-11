package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agently/api/internal/services"
)

func launch(t *testing.T, h http.Handler, slug, ip string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/workflows/"+slug+"/runs", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = ip + ":1234"
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestLaunchRunIsLimitedPerVisitor(t *testing.T) {
	t.Setenv("CLIENT_RUN_LIMIT_PER_DAY", "2")
	t.Setenv("RUN_CREDENTIAL_CHECK", "off")
	t.Setenv("AGENTLY_API_TOKEN", "")
	p := services.NewPlatform(services.Options{})
	h := NewRouter(p)
	members := p.Repos.Members.All()
	first := signedInAs(t, p, h, members[0].ID).cookie
	other := &apiClient{t: t, h: h}
	expect(t, other.do("POST", "/api/auth/signup", `{"email":"other@example.test","password":"test-password"}`), 201, "second account")
	second := other.cookie

	// A launch that never creates a run must not use up the allowance.
	if w := launch(t, h, "does-not-exist", "203.0.113.1", first); w.Code != http.StatusNotFound {
		t.Fatalf("unknown workflow: got %d", w.Code)
	}
	for i := 0; i < 2; i++ {
		if w := launch(t, h, "ai-digest", "203.0.113.1", first); w.Code != http.StatusCreated {
			t.Fatalf("launch %d: got %d: %s", i, w.Code, w.Body)
		}
	}

	w := launch(t, h, "ai-digest", "203.0.113.1", second)
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "Run limit reached") {
		t.Fatalf("over the limit: got %d: %s", w.Code, w.Body)
	}

	if w := launch(t, h, "ai-digest", "203.0.113.2", second); w.Code != http.StatusCreated {
		t.Fatalf("another visitor: got %d: %s", w.Code, w.Body)
	}
}
