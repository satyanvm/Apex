package services

// oauth_apps.go is the operator's checklist for one-click sign-in: the most
// used providers, whether each one's OAuth app is configured, and where to
// register it. GET /api/oauth/apps → Settings → Sign-in apps.
//
// Registering one app per provider and sharing it with every user is the
// "hosted shared app" model n8n Cloud uses: users click "Sign in with X" and
// never see a client id. Google and Microsoft each need just ONE app for their
// whole family (GOOGLE_CLIENT_ID / MICROSOFT_CLIENT_ID, see oauthClient).

import (
	"context"
	"sort"
	"strings"
)

// PopularOAuthApp is one row of the checklist.
type PopularOAuthApp struct {
	Type            string `json:"type"`
	Configured      bool   `json:"configured"`
	RedirectURL     string `json:"redirectUrl"`
	ClientIDEnv     string `json:"clientIdEnv"`
	ClientSecretEnv string `json:"clientSecretEnv"`
	Label           string `json:"label"`
	ConsoleURL      string `json:"consoleUrl"`
	// Family apps share client creds ("google", "microsoft"); empty otherwise.
	Family string `json:"family,omitempty"`
	// Shared env names a family app may use instead of the per-app pair.
	FamilyIDEnv     string `json:"familyClientIdEnv,omitempty"`
	FamilySecretEnv string `json:"familyClientSecretEnv,omitempty"`
}

// popularOAuthApps: credential type → developer console. Catalog types
// (slack, github, …) sign in through their linked piece, so one entry covers
// both node flavours.
var popularOAuthApps = []struct{ typ, console string }{
	{"slack", "https://api.slack.com/apps"},
	{"pieces.gmail", "https://console.cloud.google.com/apis/credentials"},
	{"pieces.google-sheets", "https://console.cloud.google.com/apis/credentials"},
	{"pieces.google-drive", "https://console.cloud.google.com/apis/credentials"},
	{"pieces.google-calendar", "https://console.cloud.google.com/apis/credentials"},
	{"pieces.google-docs", "https://console.cloud.google.com/apis/credentials"},
	{"pieces.google-forms", "https://console.cloud.google.com/apis/credentials"},
	{"pieces.youtube", "https://console.cloud.google.com/apis/credentials"},
	{"github", "https://github.com/settings/developers"},
	{"pieces.gitlab", "https://gitlab.com/-/user_settings/applications"},
	{"notion", "https://www.notion.so/profile/integrations"},
	{"hubspot", "https://developers.hubspot.com/"},
	{"pieces.salesforce", "https://login.salesforce.com/lightning/setup/NavigationMenus/home"},
	{"pieces.microsoft-outlook", "https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps"},
	{"pieces.microsoft-teams", "https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps"},
	{"pieces.microsoft-excel-365", "https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps"},
	{"pieces.microsoft-onedrive", "https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps"},
	{"pieces.linkedin", "https://www.linkedin.com/developers/apps"},
	{"asana", "https://app.asana.com/0/my-apps"},
	{"clickup", "https://app.clickup.com/settings/apps"},
	{"dropbox", "https://www.dropbox.com/developers/apps"},
	{"pieces.box", "https://app.box.com/developers/console"},
	{"pieces.zoom", "https://marketplace.zoom.us/develop/create"},
	{"intercom", "https://app.intercom.com/a/apps/_/developer-hub"},
	{"typeform", "https://admin.typeform.com/account#/section/apps"},
	{"todoist", "https://developer.todoist.com/appconsole.html"},
	{"pieces.mailchimp", "https://admin.mailchimp.com/account/oauth2/"},
	{"pieces.pipedrive", "https://developers.pipedrive.com/"},
	{"pieces.quickbooks", "https://developer.intuit.com/app/developer/dashboard"},
	{"pieces.xero", "https://developer.xero.com/app/manage"},
	{"pieces.figma", "https://www.figma.com/developers/apps"},
}

// PopularApps returns the checklist (supported providers only), unconfigured
// first so the to-do list reads top-down.
func (s *OAuthConnectService) PopularApps(ctx context.Context) []PopularOAuthApp {
	apps := s.loadApps(ctx)
	out := []PopularOAuthApp{}
	for _, a := range popularOAuthApps {
		typ := a.typ
		app, ok := apps[typ]
		if !ok {
			typ = "pieces." + typ
			app, ok = apps[typ]
		}
		if !ok || !usableApp(app) {
			continue
		}
		_, _, ready := oauthClient(typ, app.AuthURL)
		slug := strings.TrimPrefix(typ, "pieces.")
		prefix := "OAUTH_" + nonEnv.ReplaceAllString(strings.ToUpper(slug), "_")
		row := PopularOAuthApp{Type: typ, Label: slug, Configured: ready, ConsoleURL: a.console, RedirectURL: s.RedirectURL(), ClientIDEnv: prefix + "_CLIENT_ID", ClientSecretEnv: prefix + "_CLIENT_SECRET"}
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Configured && out[j].Configured })
	return out
}
