package services

// whatsapp_service.go — one-click "Connect WhatsApp" through Meta's Embedded
// Signup (Facebook Login for Business). It replaces typing a System User token
// and a Business Account ID by hand:
//
//  1. The browser loads the Facebook JS SDK with the app id + Embedded Signup
//     configuration id from GET /api/integrations/whatsapp/config and calls
//     FB.login. The user logs in and picks (or creates) a WhatsApp Business
//     Account and phone number in Meta's own popup.
//  2. Meta hands the page a short-lived `code` (plus, through a postMessage
//     session-info event, the chosen WABA id and phone number id).
//  3. POST /api/integrations/whatsapp/connect exchanges the code for a business
//     token server-side (the app secret never reaches the browser), finds the
//     WABA from the token's granted scopes when the page did not report it,
//     lists its phone numbers, and stores an ordinary `pieces.whatsapp`
//     credential {access_token, businessAccountId}. The existing WhatsApp piece
//     nodes therefore use it with no runtime change.
//  4. Numbers that are not on the Cloud API yet (a number newly added during
//     signup) are activated with POST /api/integrations/whatsapp/register and a
//     6-digit two-step-verification PIN the user chooses.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/agently/api/internal/domain"
)

// whatsappCredentialType is the generated credential-type id of the
// Activepieces WhatsApp Business piece (credential-types.generated.json).
const whatsappCredentialType = "pieces.whatsapp"

const defaultGraphVersion = "v23.0"

// WhatsAppService runs the Embedded Signup exchange and stores the result as a
// pieces.whatsapp credential.
type WhatsAppService struct {
	deps         Deps
	creds        *CredentialService
	appID        string
	appSecret    string
	configID     string
	graphVersion string
	graphBase    string // https://graph.facebook.com; overridden in tests
	http         *http.Client
}

func NewWhatsAppService(deps Deps, creds *CredentialService, client *http.Client) *WhatsAppService {
	return &WhatsAppService{
		deps:         deps,
		creds:        creds,
		appID:        strings.TrimSpace(os.Getenv("META_APP_ID")),
		appSecret:    strings.TrimSpace(os.Getenv("META_APP_SECRET")),
		configID:     strings.TrimSpace(os.Getenv("WHATSAPP_EMBEDDED_SIGNUP_CONFIG_ID")),
		graphVersion: envOrDefault("META_GRAPH_VERSION", defaultGraphVersion),
		graphBase:    "https://graph.facebook.com",
		http:         client,
	}
}

// WhatsAppConfig is what the browser needs to start Embedded Signup. All of it
// is public (the app id and configuration id are visible in any FB.login page);
// the app secret stays on the server.
type WhatsAppConfig struct {
	Configured   bool   `json:"configured"`
	AppID        string `json:"appId,omitempty"`
	ConfigID     string `json:"configId,omitempty"`
	GraphVersion string `json:"graphVersion,omitempty"`
}

func (s *WhatsAppService) Configured() bool {
	return s.appID != "" && s.appSecret != "" && s.configID != ""
}

func (s *WhatsAppService) Config() WhatsAppConfig {
	if !s.Configured() {
		return WhatsAppConfig{Configured: false}
	}
	return WhatsAppConfig{Configured: true, AppID: s.appID, ConfigID: s.configID, GraphVersion: s.graphVersion}
}

// WhatsAppPhone is one phone number on the connected business account.
type WhatsAppPhone struct {
	ID                 string `json:"id"`
	DisplayPhoneNumber string `json:"displayPhoneNumber"`
	VerifiedName       string `json:"verifiedName"`
	// NeedsRegistration is true when the number is not on the Cloud API yet,
	// so sends fail until it is registered with a PIN.
	NeedsRegistration bool `json:"needsRegistration"`
}

// WhatsAppConnectInput is the browser's report after FB.login.
type WhatsAppConnectInput struct {
	Code          string `json:"code"`
	WABAID        string `json:"wabaId"`        // from the WA_EMBEDDED_SIGNUP session event; optional
	PhoneNumberID string `json:"phoneNumberId"` // likewise; optional
	Name          string `json:"name"`          // credential name; optional
}

// WhatsAppConnectResult is the stored credential plus what was found.
type WhatsAppConnectResult struct {
	Credential        CredentialSummary `json:"credential"`
	BusinessAccountID string            `json:"businessAccountId"`
	PhoneNumbers      []WhatsAppPhone   `json:"phoneNumbers"`
}

// Connect exchanges the Embedded Signup code and stores a pieces.whatsapp
// credential.
func (s *WhatsAppService) Connect(ctx context.Context, owner *domain.MemberId, in WhatsAppConnectInput) (WhatsAppConnectResult, error) {
	if !s.Configured() {
		return WhatsAppConnectResult{}, domain.Errorf(domain.CodeValidationFailed,
			"WhatsApp connect is not configured (set META_APP_ID, META_APP_SECRET and WHATSAPP_EMBEDDED_SIGNUP_CONFIG_ID)")
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return WhatsAppConnectResult{}, domain.BadRequest("code is required")
	}

	token, err := s.exchangeCode(ctx, code)
	if err != nil {
		return WhatsAppConnectResult{}, err
	}

	granted, err := s.grantedWABAs(ctx, token)
	if err != nil {
		return WhatsAppConnectResult{}, err
	}
	wabaID := strings.TrimSpace(in.WABAID)
	switch {
	case wabaID != "":
		// The page-reported id must be one this token was actually granted.
		if len(granted) > 0 && !contains(granted, wabaID) {
			return WhatsAppConnectResult{}, domain.BadRequest("the selected WhatsApp Business Account was not granted to this app")
		}
	case len(granted) == 1:
		wabaID = granted[0]
	case len(granted) == 0:
		return WhatsAppConnectResult{}, domain.Errorf(domain.CodeValidationFailed,
			"Meta did not grant access to any WhatsApp Business Account; finish the signup popup and pick an account")
	default:
		return WhatsAppConnectResult{}, domain.Errorf(domain.CodeValidationFailed,
			"several WhatsApp Business Accounts were shared; reconnect and pick just one")
	}

	phones, err := s.phoneNumbers(ctx, token, wabaID)
	if err != nil {
		return WhatsAppConnectResult{}, err
	}
	// Put the number picked in the popup first so the UI can default to it.
	if pid := strings.TrimSpace(in.PhoneNumberID); pid != "" {
		for i, p := range phones {
			if p.ID == pid && i > 0 {
				phones[0], phones[i] = phones[i], phones[0]
				break
			}
		}
	}

	// Subscribing the app to the WABA is part of Meta's onboarding steps; it is
	// needed for inbound webhooks, not for sending, so a failure only logs.
	if err := s.subscribeApp(ctx, token, wabaID); err != nil {
		s.deps.Logger.Warn("whatsapp subscribed_apps failed", "waba", wabaID, "error", err.Error())
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "WhatsApp"
		if len(phones) > 0 {
			label := phones[0].VerifiedName
			if phones[0].DisplayPhoneNumber != "" {
				if label != "" {
					label += " "
				}
				label += "(" + phones[0].DisplayPhoneNumber + ")"
			}
			if label != "" {
				name = "WhatsApp – " + label
			}
		}
	}
	cred, err := s.creds.Create(owner, name, whatsappCredentialType, map[string]any{
		"access_token":      token,
		"businessAccountId": wabaID,
	})
	if err != nil {
		return WhatsAppConnectResult{}, err
	}
	s.deps.Logger.Info("whatsapp account connected", "credential", string(cred.ID), "waba", wabaID, "phones", len(phones))
	return WhatsAppConnectResult{Credential: cred, BusinessAccountID: wabaID, PhoneNumbers: phones}, nil
}

var pinPattern = regexp.MustCompile(`^\d{6}$`)

// Register puts a phone number on the Cloud API using the token stored in a
// pieces.whatsapp credential. pin becomes (or must match) the number's
// two-step-verification PIN.
func (s *WhatsAppService) Register(ctx context.Context, owner *domain.MemberId, credentialID domain.CredentialId, phoneNumberID, pin string) error {
	if !pinPattern.MatchString(pin) {
		return domain.BadRequest("pin must be 6 digits")
	}
	phoneNumberID = strings.TrimSpace(phoneNumberID)
	if phoneNumberID == "" {
		return domain.BadRequest("phoneNumberId is required")
	}
	c, ok := s.deps.Repos.Credentials.GetByID(credentialID)
	if !ok || !sameOwner(c.OwnerID,owner) || c.WorkspaceID != s.deps.Repos.Workspace.Get().ID || c.Type != whatsappCredentialType {
		return domain.NotFound("Credential")
	}
	token, _ := c.Data["access_token"].(string)
	waba, _ := c.Data["businessAccountId"].(string)
	if token == "" {
		return domain.BadRequest("the credential has no access token")
	}
	// Only numbers of this credential's account may be registered through it.
	if waba != "" {
		phones, err := s.phoneNumbers(ctx, token, waba)
		if err != nil {
			return err
		}
		found := false
		for _, p := range phones {
			found = found || p.ID == phoneNumberID
		}
		if !found {
			return domain.BadRequest("that phone number does not belong to this WhatsApp Business Account")
		}
	}
	form := url.Values{"messaging_product": {"whatsapp"}, "pin": {pin}}
	_, err := s.graph(ctx, http.MethodPost, "/"+url.PathEscape(phoneNumberID)+"/register", token, form)
	return err
}

/* ------------------------------ Graph calls ------------------------------ */

func (s *WhatsAppService) exchangeCode(ctx context.Context, code string) (string, error) {
	q := url.Values{
		"client_id":     {s.appID},
		"client_secret": {s.appSecret},
		"code":          {code},
	}
	body, err := s.graph(ctx, http.MethodGet, "/oauth/access_token?"+q.Encode(), "", nil)
	if err != nil {
		return "", err
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &tok); err != nil || tok.AccessToken == "" {
		return "", domain.Errorf(domain.CodeInternal, "Meta returned no access token for the signup code")
	}
	return tok.AccessToken, nil
}

// grantedWABAs reads the WABA ids the user shared with the app from the
// token's granular scopes.
func (s *WhatsAppService) grantedWABAs(ctx context.Context, token string) ([]string, error) {
	q := url.Values{"input_token": {token}}
	body, err := s.graph(ctx, http.MethodGet, "/debug_token?"+q.Encode(), s.appID+"|"+s.appSecret, nil)
	if err != nil {
		return nil, err
	}
	var dbg struct {
		Data struct {
			IsValid        bool `json:"is_valid"`
			GranularScopes []struct {
				Scope     string   `json:"scope"`
				TargetIDs []string `json:"target_ids"`
			} `json:"granular_scopes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &dbg); err != nil {
		return nil, domain.Errorf(domain.CodeInternal, "could not read Meta's token details")
	}
	if !dbg.Data.IsValid {
		return nil, domain.Errorf(domain.CodeValidationFailed, "Meta reports the signup token as invalid")
	}
	var ids []string
	for _, g := range dbg.Data.GranularScopes {
		if g.Scope != "whatsapp_business_management" {
			continue
		}
		for _, id := range g.TargetIDs {
			if id != "" && !contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

func (s *WhatsAppService) phoneNumbers(ctx context.Context, token, wabaID string) ([]WhatsAppPhone, error) {
	q := url.Values{"fields": {"id,display_phone_number,verified_name,platform_type"}}
	body, err := s.graph(ctx, http.MethodGet, "/"+url.PathEscape(wabaID)+"/phone_numbers?"+q.Encode(), token, nil)
	if err != nil {
		return nil, err
	}
	var page struct {
		Data []struct {
			ID                 string `json:"id"`
			DisplayPhoneNumber string `json:"display_phone_number"`
			VerifiedName       string `json:"verified_name"`
			PlatformType       string `json:"platform_type"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, domain.Errorf(domain.CodeInternal, "could not read the account's phone numbers")
	}
	out := make([]WhatsAppPhone, 0, len(page.Data))
	for _, p := range page.Data {
		out = append(out, WhatsAppPhone{
			ID:                 p.ID,
			DisplayPhoneNumber: p.DisplayPhoneNumber,
			VerifiedName:       p.VerifiedName,
			NeedsRegistration:  p.PlatformType != "" && p.PlatformType != "CLOUD_API",
		})
	}
	return out, nil
}

func (s *WhatsAppService) subscribeApp(ctx context.Context, token, wabaID string) error {
	_, err := s.graph(ctx, http.MethodPost, "/"+url.PathEscape(wabaID)+"/subscribed_apps", token, url.Values{})
	return err
}

// graph calls the Graph API and turns a non-2xx answer into an error carrying
// Meta's own message (never the token).
func (s *WhatsAppService) graph(ctx context.Context, method, path, token string, form url.Values) ([]byte, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, s.graphBase+"/"+s.graphVersion+path, body)
	if err != nil {
		return nil, err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, domain.Errorf(domain.CodeInternal, "could not reach Meta: %s", err.Error())
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		msg := fmt.Sprintf("status %d", resp.StatusCode)
		if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
			msg = e.Error.Message
		}
		return nil, domain.Errorf(domain.CodeValidationFailed, "Meta rejected the request: %s", msg)
	}
	return raw, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
