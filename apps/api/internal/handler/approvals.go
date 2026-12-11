package handler

// approvals.go exposes the Inbox (services/approval_service.go).

import (
	"net/http"

	"github.com/agently/api/internal/domain"
	"github.com/agently/api/internal/domain/validate"
	"github.com/agently/api/internal/services"
	"github.com/go-chi/chi/v5"
)

func canReviewRun(p *services.Platform, r *http.Request, id domain.RunId) bool {
	m, ok := currentMember(r)
	if !ok {
		return false
	}
	run, ok := p.Repos.Runs.GetByID(id)
	if !ok {
		return false
	}
	wf, ok := p.Repos.Workflows.GetByID(run.WorkflowID)
	return ok && wf.OwnerID != nil && *wf.OwnerID == m.ID
}
func requireApproval(p *services.Platform, r *http.Request) error {
	id := domain.ApprovalId(chi.URLParam(r, "id"))
	row, ok := p.Repos.Approvals.GetByID(id)
	if !ok || !canReviewRun(p, r, row.RunID) {
		return domain.NotFound("approval")
	}
	return nil
}
func listApprovals(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle(w, func() (any, int, error) {
			q, err := validate.ParseListApprovalsQuery(r.URL.Query())
			if err != nil {
				return nil, 0, err
			}
			items := p.Approvals.List(q)
			visible := items[:0]
			for _, item := range items {
				if canReviewRun(p, r, item.RunID) {
					visible = append(visible, item)
				}
			}
			return visible, http.StatusOK, nil
		})
	}
}

func getApproval(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle(w, func() (any, int, error) {
			if err := requireApproval(p, r); err != nil {
				return nil, 0, err
			}
			d, err := p.Approvals.Get(domain.ApprovalId(chi.URLParam(r, "id")))
			return d, http.StatusOK, err
		})
	}
}

func decideApproval(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle(w, func() (any, int, error) {
			if err := requireApproval(p, r); err != nil {
				return nil, 0, err
			}
			body, _ := decodeBody(r)
			in, err := validate.ParseDecisionInput(body)
			if err != nil {
				return nil, 0, err
			}
			d, err := p.Approvals.Decide(domain.ApprovalId(chi.URLParam(r, "id")), in)
			return d, http.StatusOK, err
		})
	}
}

func approvalHistory(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle(w, func() (any, int, error) {
			if err := requireApproval(p, r); err != nil {
				return nil, 0, err
			}
			h, err := p.Approvals.History(domain.ApprovalId(chi.URLParam(r, "id")))
			return h, http.StatusOK, err
		})
	}
}
