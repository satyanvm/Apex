package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agently/api/internal/platform"
)

func TestVisitorDashboardAccessAndCounts(t *testing.T) {
	_, h := newTestAPI(t)
	client := &apiClient{t: t, h: h}
	visit := func(c *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/public/visit", nil)
		if c != nil {
			req.AddCookie(c)
		}
		req.Header.Set("X-Apex-Page", "home")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		expect(t, w, http.StatusNoContent, "record page view")
		return w
	}
	anon := visit(nil).Result().Cookies()[0]
	visit(anon)
	expect(t, client.do("GET", "/api/visitors", ""), http.StatusUnauthorized, "anonymous dashboard")
	w := client.do("POST", "/api/auth/signup", `{"email":"owner@test.dev","password":"owner password"}`)
	expect(t, w, http.StatusCreated, "signup")
	var account struct{ User accountUser }
	if err := json.Unmarshal(w.Body.Bytes(), &account); err != nil {
		t.Fatal(err)
	}
	visit(client.cookie)
	t.Setenv("VISITOR_ADMIN_MEMBER_ID", "mem_someone_else")
	expect(t, client.do("GET", "/api/visitors", ""), http.StatusForbidden, "ordinary account dashboard")
	t.Setenv("VISITOR_ADMIN_MEMBER_ID", string(account.User.ID))
	w = client.do("GET", "/api/visitors", "")
	expect(t, w, http.StatusOK, "owner dashboard")
	var result struct{ Visitors []platform.Visitor }
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Visitors) != 2 || result.Visitors[0].Email != "owner@test.dev" || result.Visitors[0].Views != 1 || result.Visitors[1].Email != "" || result.Visitors[1].Views != 2 {
		t.Fatalf("unexpected visitors: %+v", result.Visitors)
	}
}
