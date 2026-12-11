package handler

import (
	"os"

	"github.com/agently/api/internal/services"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// NewRouter mounts every API route under /api. The path table mirrors the TS
// contract in packages/contracts/src/api.ts exactly.
func NewRouter(p *services.Platform) chi.Router {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)
	r.Use(corsMiddleware())
	r.Use(authMiddleware(os.Getenv("AGENTLY_API_TOKEN")))
	r.Use(sessionMiddleware(p))
	r.Use(middleware.Recoverer)

	auth := newAuthHandlers(p)
	r.Route("/api", func(r chi.Router) {
		r.Get("/health", health(p))

		r.Post("/auth/signup", auth.signUp)
		r.Post("/auth/signin", auth.signIn)
		r.Post("/auth/signout", auth.signOut)
		r.Get("/auth/me", auth.me)
		r.Get("/auth/providers", authProviders(p))
		r.Get("/auth/google/start", auth.googleStart)
		r.Get("/auth/google/callback", auth.googleCallback)

		// Anonymous playground: streams a compile, never saves or runs anything.
		r.Post("/public/compile", newPublicCompiler().handler())

		r.Post("/public/visit", recordVisit(p))
		r.Get("/visitors", listVisitors(p))

		r.Get("/dashboard", dashboard(p))

		r.Get("/workflows", listWorkflows(p))
		r.Post("/workflows", createWorkflow(p))
		r.Post("/workflows/plan", planWorkflow(p))
		r.Get("/workflows/{slug}", getWorkflow(p))
		r.Get("/workflows/{slug}/graph", graphWorkflow(p))
		r.Put("/workflows/{slug}/graph", saveWorkflowGraph(p))
		r.Get("/workflows/{slug}/node-data", workflowNodeData(p))
		r.Put("/workflows/{slug}/settings", updateWorkflowSettings(p))
		r.Post("/workflows/{slug}/runs", launchRun(p))
		// Run preflight: which accounts the graph still needs, and a one-step
		// "use this credential on every node that needs it".
		r.Get("/workflows/{slug}/preflight", runPreflight(p))
		r.Post("/workflows/{slug}/credentials", applyWorkflowCredential(p))
		r.Get("/workflows/{slug}/runs", listWorkflowRuns(p))

		// Piece trigger lifecycle + webhook ingress (pieces-runtime-contract,
		// triggers section). /hooks is the provider-facing delivery URL.
		r.Post("/workflows/{slug}/triggers/{nodeKey}/enable", triggerLifecycle(p, "enable"))
		r.Post("/workflows/{slug}/triggers/{nodeKey}/disable", triggerLifecycle(p, "disable"))
		r.Post("/workflows/{slug}/triggers/{nodeKey}/poll", triggerPoll(p))
		r.Post("/hooks/{slug}/{nodeKey}", pieceHook(p))

		r.Get("/runs", listRuns(p))
		r.Get("/runs/{id}", getRun(p))
		r.Post("/runs/{id}/cancel", cancelRun(p))
		r.Get("/runs/{id}/logs", listLogs(p))
		r.Get("/runs/{id}/logs/stream", streamLogs(p))
		r.Get("/runs/{id}/artifacts/{artifactId}/download", downloadArtifact(p))
		r.Get("/runs/{id}/browser", getBrowserSession(p))

		r.Get("/agents", listAgents(p))
		r.Post("/agents", createAgent(p))

		r.Get("/notifications", listNotifications(p))
		r.Post("/notifications/read-all", markAllNotificationsRead(p))
		r.Post("/notifications/{id}/read", markNotificationRead(p))

		r.Get("/activity", activityFeed(p))

		// Third-party account connections (OAuth2). connect/callback are browser
		// navigations (302s), not JSON endpoints.
		// DB-backed credential store (docs/credentials-contract.md §4). Values
		// are write-only; responses expose which keys are set, never the secrets.
		r.Get("/credentials", listCredentials(p))
		r.Post("/credentials", createCredential(p))
		r.Put("/credentials/{id}", updateCredential(p))
		r.Delete("/credentials/{id}", deleteCredential(p))

		// Approvals: drafts waiting for a person (services/approval_service.go).
		r.Get("/approvals", listApprovals(p))
		r.Get("/approvals/{id}", getApproval(p))
		r.Get("/approvals/{id}/history", approvalHistory(p))
		r.Post("/approvals/{id}/decision", decideApproval(p))

		// Dynamic-prop options for pieces.* nodes (proxied to the pieces worker).
		r.Post("/pieces/options", piecesOptions(p))

		// One-click account connections: OAuth2 popups and Telegram deep links.
		r.Get("/oauth/apps", oauthApps(p))
		r.Get("/oauth/callback", oauthCallback(p))
		r.Get("/oauth/{type}/start", oauthStart(p))
		r.Get("/connect/telegram", telegramInfo(p))
		r.Post("/connect/telegram/start", telegramStart(p))
		r.Get("/connect/telegram/status", telegramStatus(p))
		r.Get("/connect/telegram/chats", telegramChats(p))

		r.Get("/integrations", listIntegrations(p))
		r.Get("/integrations/google/connect", connectGoogle(p))
		r.Get("/integrations/google/callback", googleCallback(p))
		r.Post("/integrations/google/disconnect", disconnectGoogle(p))
		// WhatsApp Embedded Signup: the browser runs FB.login, then hands the
		// code here; the result is a stored pieces.whatsapp credential.
		r.Get("/integrations/whatsapp/config", whatsappConfig(p))
		r.Post("/integrations/whatsapp/connect", whatsappConnect(p))
		r.Post("/integrations/whatsapp/register", whatsappRegister(p))

		r.Get("/events/stream", eventsStream(p))
	})

	return r
}
