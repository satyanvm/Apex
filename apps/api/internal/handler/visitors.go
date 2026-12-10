package handler

import (
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/agently/api/internal/domain"
	"github.com/agently/api/internal/services"
	"github.com/google/uuid"
)

func visitorAdmin(m domain.Member) bool {
	return m.ID != "" && string(m.ID) == os.Getenv("VISITOR_ADMIN_MEMBER_ID")
}

func recordVisit(p *services.Platform) http.HandlerFunc {
	limit := services.NewRateLimiter(600, time.Minute, time.Now)
	return func(w http.ResponseWriter, r *http.Request) {
		page := r.Header.Get("X-Apex-Page")
		switch page {
		case "home", "playground", "signin", "signup", "workflows", "dashboard", "agents", "runs", "browser", "notifications", "settings", "visitors", "other":
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if ok, _ := limit.Take(clientKey(r)); !ok {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		var member *domain.Member
		var key string
		if m, ok := memberFromCookie(p, r); ok {
			member = &m
			key = string(m.ID)
		} else {
			var id uuid.UUID
			if c, err := r.Cookie("apex_visitor"); err == nil {
				id, _ = uuid.Parse(c.Value)
			}
			if id == uuid.Nil {
				id = uuid.New()
				http.SetCookie(w, &http.Cookie{Name: "apex_visitor", Value: id.String(), Path: "/api/public/visit", MaxAge: 31536000, HttpOnly: true, Secure: os.Getenv("ENV") == "production", SameSite: http.SameSiteLaxMode})
			}
			key = "anon_" + id.String()
		}
		if err := p.Repos.Visitors.Record(r.Context(), key, member, page); err != nil {
			fail(w, domain.CodeInternal, "Could not record visit", nil)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func listVisitors(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		handle(w, func() (any, int, error) {
			m, _ := currentMember(r)
			if !visitorAdmin(m) {
				return nil, 0, domain.Forbidden("Site owner access required.")
			}
			offset := 0
			if s := r.URL.Query().Get("offset"); s != "" {
				var err error
				offset, err = strconv.Atoi(s)
				if err != nil || offset < 0 {
					return nil, 0, domain.BadRequest("Invalid offset")
				}
			}
			const size = 50
			rows, err := p.Repos.Visitors.List(r.Context(), offset, size+1)
			if err != nil {
				return nil, 0, err
			}
			return map[string]any{"visitors": rows[:min(size, len(rows))], "hasMore": len(rows) > size}, 200, nil
		})
	}
}
