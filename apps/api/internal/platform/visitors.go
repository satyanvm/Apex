package platform

import (
	"context"
	"sort"
	"time"

	"github.com/agently/api/internal/domain"
)

type Visitor struct {
	ID        string    `json:"id"`
	Name      string    `json:"name,omitempty"`
	Email     string    `json:"email,omitempty"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
	Views     int64     `json:"views"`
	Page      string    `json:"page"`
}

type VisitorRepo interface {
	Record(ctx context.Context, key string, member *domain.Member, page string) error
	List(ctx context.Context, offset, limit int) ([]Visitor, error)
}

type memoryVisitors struct{ s *store }

func (r *memoryVisitors) Record(_ context.Context, key string, m *domain.Member, page string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if r.s.visitors == nil {
		r.s.visitors = make(map[string]Visitor)
	}
	v := r.s.visitors[key]
	now := time.Now().UTC()
	if v.Views == 0 {
		v.ID = key
		v.FirstSeen = now
	}
	if m != nil {
		v.Name = m.Name
		v.Email = m.Email
	}
	v.LastSeen = now
	v.Page = page
	v.Views++
	r.s.visitors[key] = v
	return nil
}

func (r *memoryVisitors) List(_ context.Context, offset, limit int) ([]Visitor, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	rows := make([]Visitor, 0, len(r.s.visitors))
	for _, v := range r.s.visitors {
		rows = append(rows, v)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].LastSeen.Equal(rows[j].LastSeen) {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].LastSeen.After(rows[j].LastSeen)
	})
	start := min(offset, len(rows))
	return rows[start:min(start+limit, len(rows))], nil
}

type pgVisitors struct{ s *pgStore }

func (r *pgVisitors) Record(ctx context.Context, key string, m *domain.Member, page string) error {
	var memberID *domain.MemberId
	if m != nil {
		memberID = &m.ID
	}
	_, err := r.s.pool.Exec(ctx, `insert into site_visitors(visitor_key,member_id,last_page) values($1,$2,$3)
 on conflict(visitor_key) do update set page_views=site_visitors.page_views+1,
 last_page=case when excluded.last_seen >= site_visitors.last_seen then excluded.last_page else site_visitors.last_page end,
 last_seen=greatest(site_visitors.last_seen,excluded.last_seen)`, key, memberID, page)
	return err
}

func (r *pgVisitors) List(ctx context.Context, offset, limit int) ([]Visitor, error) {
	rows, err := r.s.pool.Query(ctx, `select v.visitor_key, coalesce(m.name,''), coalesce(m.email,''),
 v.first_seen,v.last_seen,v.page_views,v.last_page from site_visitors v left join members m on m.id=v.member_id
 order by v.last_seen desc,v.visitor_key limit $1 offset $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Visitor{}
	for rows.Next() {
		var v Visitor
		if err := rows.Scan(&v.ID, &v.Name, &v.Email, &v.FirstSeen, &v.LastSeen, &v.Views, &v.Page); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
