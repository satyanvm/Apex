package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agently/api/internal/services"
)

// testServer is an in-memory platform behind the real router.
func intelServer(t *testing.T) (*services.Platform, http.Handler) {
	t.Helper()
	p := services.NewPlatform(services.Options{})
	h := NewRouter(p)
	wf, _ := p.Repos.Workflows.GetBySlug("ai-digest")
	cookie := signedInAs(t, p, h, *wf.OwnerID).cookie
	return p, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { r.AddCookie(cookie); h.ServeHTTP(w, r) })
}

func call(t *testing.T, h http.Handler, method, path string, body any) (*httptest.ResponseRecorder, any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func dataOf(body any) map[string]any {
	d, _ := body.(map[string]any)
	return d
}

func listOf(body any) []any {
	l, _ := body.([]any)
	return l
}
