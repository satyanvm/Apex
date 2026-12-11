package handler

import (
	"net/http"

	"github.com/agently/api/internal/domain"
	"github.com/agently/api/internal/services"
)

// integrations.go exposes the OAuth2 "Connect Gmail" flow + connection status.
//
//	GET  /api/integrations                       → status of all providers
//	GET  /api/integrations/google/connect        → 302 to Google consent
//	GET  /api/integrations/google/callback       → handles Google's redirect
//	POST /api/integrations/google/disconnect     → remove the connection

// listIntegrations returns connection status for the providers the UI shows.
func listIntegrations(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle(w, func() (any, int, error) {
			return map[string]any{
				"items": []services.IntegrationStatus{p.Integrations.Status("google")},
			}, http.StatusOK, nil
		})
	}
}

// connectGoogle redirects the browser to Google's consent screen.
func connectGoogle(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authURL, err := p.Integrations.AuthURL()
		if err != nil {
			// No JSON here — this is a browser navigation. Show a plain message.
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, authURL, http.StatusFound)
	}
}

// googleCallback handles Google's redirect: exchange code → store token → bounce
// the browser back into the app (success or error reflected in the query string).
func googleCallback(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		state := r.URL.Query().Get("state")
		if err := p.Integrations.HandleCallback(r.Context(), code, state); err != nil {
			p.Logger.Error("google oauth callback failed", "error", err.Error())
			http.Redirect(w, r, p.Integrations.AppRedirect("error"), http.StatusFound)
			return
		}
		http.Redirect(w, r, p.Integrations.AppRedirect("connected"), http.StatusFound)
	}
}

// disconnectGoogle removes the stored Google connection.
func disconnectGoogle(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle(w, func() (any, int, error) {
			return map[string]any{"disconnected": p.Integrations.Disconnect("google")}, http.StatusOK, nil
		})
	}
}

// WhatsApp Embedded Signup (services/whatsapp_service.go).
//
//	GET  /api/integrations/whatsapp/config    → {configured, appId, configId, graphVersion}
//	POST /api/integrations/whatsapp/connect   → {code, wabaId?, phoneNumberId?, name?}
//	                                            → 201 {credential, businessAccountId, phoneNumbers}
//	POST /api/integrations/whatsapp/register  → {credentialId, phoneNumberId, pin} → 200 {registered}

func whatsappConfig(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle(w, func() (any, int, error) {
			return p.WhatsApp.Config(), http.StatusOK, nil
		})
	}
}

func whatsappConnect(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle(w, func() (any, int, error) {
			body, _ := decodeBody(r)
			res, err := p.WhatsApp.Connect(r.Context(), actorID(r), services.WhatsAppConnectInput{
				Code:          bodyString(body, "code"),
				WABAID:        bodyString(body, "wabaId"),
				PhoneNumberID: bodyString(body, "phoneNumberId"),
				Name:          bodyString(body, "name"),
			})
			if err != nil {
				return nil, 0, err
			}
			return res, http.StatusCreated, nil
		})
	}
}

func whatsappRegister(p *services.Platform) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle(w, func() (any, int, error) {
			body, _ := decodeBody(r)
			err := p.WhatsApp.Register(r.Context(), actorID(r),
				domain.CredentialId(bodyString(body, "credentialId")),
				bodyString(body, "phoneNumberId"),
				bodyString(body, "pin"))
			if err != nil {
				return nil, 0, err
			}
			return map[string]any{"registered": true}, http.StatusOK, nil
		})
	}
}

// bodyString reads a string field from a decoded JSON body ("" when absent).
func bodyString(body map[string]any, key string) string {
	if body == nil {
		return ""
	}
	s, _ := body[key].(string)
	return s
}
