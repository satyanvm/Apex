package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeGraph stands in for graph.facebook.com and records what was called.
func fakeGraph(t *testing.T, granted []string) (*httptest.Server, *[]string) {
	t.Helper()
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v23.0/oauth/access_token":
			if r.URL.Query().Get("code") != "good-code" || r.URL.Query().Get("client_secret") != "secret" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"Invalid verification code format."}}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"biz-token","token_type":"bearer"}`))
		case r.URL.Path == "/v23.0/debug_token":
			if r.Header.Get("Authorization") != "Bearer app-id|secret" {
				t.Errorf("debug_token auth = %q", r.Header.Get("Authorization"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"is_valid": true,
				"granular_scopes": []map[string]any{
					{"scope": "whatsapp_business_messaging", "target_ids": granted},
					{"scope": "whatsapp_business_management", "target_ids": granted},
				},
			}})
		case strings.HasSuffix(r.URL.Path, "/phone_numbers"):
			if r.Header.Get("Authorization") != "Bearer biz-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"data":[
				{"id":"111","display_phone_number":"+1 555 0100","verified_name":"Acme","platform_type":"CLOUD_API"},
				{"id":"222","display_phone_number":"+1 555 0199","verified_name":"Acme","platform_type":"NOT_APPLICABLE"}]}`))
		case strings.HasSuffix(r.URL.Path, "/subscribed_apps"):
			_, _ = w.Write([]byte(`{"success":true}`))
		case strings.HasSuffix(r.URL.Path, "/register"):
			_ = r.ParseForm()
			if r.PostForm.Get("pin") != "123456" || r.PostForm.Get("messaging_product") != "whatsapp" {
				t.Errorf("register form = %v", r.PostForm)
			}
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func newTestWhatsApp(t *testing.T, granted []string) (*Platform, *WhatsAppService, *[]string) {
	t.Helper()
	p := newTestPlatform()
	srv, calls := fakeGraph(t, granted)
	wa := p.WhatsApp
	wa.appID, wa.appSecret, wa.configID = "app-id", "secret", "cfg-1"
	wa.graphVersion, wa.graphBase, wa.http = "v23.0", srv.URL, srv.Client()
	return p, wa, calls
}

func TestWhatsAppConfigHidesSecret(t *testing.T) {
	_, wa, _ := newTestWhatsApp(t, nil)
	b, _ := json.Marshal(wa.Config())
	if strings.Contains(string(b), "secret") || !strings.Contains(string(b), `"configId":"cfg-1"`) {
		t.Fatalf("config = %s", b)
	}
	wa.appSecret = ""
	if wa.Config().Configured {
		t.Fatal("config without secret reported configured")
	}
}

func TestWhatsAppConnectStoresPiecesCredential(t *testing.T) {
	p, wa, calls := newTestWhatsApp(t, []string{"waba-9"})
	res, err := wa.Connect(context.Background(), nil, WhatsAppConnectInput{Code: "good-code", PhoneNumberID: "222"})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if res.BusinessAccountID != "waba-9" {
		t.Fatalf("waba = %q", res.BusinessAccountID)
	}
	if len(res.PhoneNumbers) != 2 || res.PhoneNumbers[0].ID != "222" || !res.PhoneNumbers[0].NeedsRegistration || res.PhoneNumbers[1].NeedsRegistration {
		t.Fatalf("phones = %+v", res.PhoneNumbers)
	}
	if res.Credential.Type != "pieces.whatsapp" || res.Credential.Name != "WhatsApp – Acme (+1 555 0199)" {
		t.Fatalf("credential = %+v", res.Credential)
	}
	stored, ok := p.Repos.Credentials.GetByID(res.Credential.ID)
	if !ok || stored.Data["access_token"] != "biz-token" || stored.Data["businessAccountId"] != "waba-9" {
		t.Fatalf("stored = %+v", stored.Data)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "biz-token") {
		t.Fatal("connect response leaked the access token")
	}
	if !strings.Contains(strings.Join(*calls, ","), "POST /v23.0/waba-9/subscribed_apps") {
		t.Fatalf("app not subscribed: %v", *calls)
	}
}

func TestWhatsAppConnectRejects(t *testing.T) {
	cases := []struct {
		name    string
		granted []string
		in      WhatsAppConnectInput
		want    string
	}{
		{"bad code", []string{"w"}, WhatsAppConnectInput{Code: "nope"}, "Invalid verification code"},
		{"no code", []string{"w"}, WhatsAppConnectInput{}, "code is required"},
		{"waba not granted", []string{"w"}, WhatsAppConnectInput{Code: "good-code", WABAID: "other"}, "not granted"},
		{"nothing granted", nil, WhatsAppConnectInput{Code: "good-code"}, "did not grant"},
		{"several granted", []string{"a", "b"}, WhatsAppConnectInput{Code: "good-code"}, "several"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, wa, _ := newTestWhatsApp(t, tc.granted)
			_, err := wa.Connect(context.Background(), nil, tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if n := len(p.Credentials.List(nil)); n != 0 {
				t.Fatalf("%d credentials stored after a failed connect", n)
			}
		})
	}
}

func TestWhatsAppRegister(t *testing.T) {
	_, wa, calls := newTestWhatsApp(t, []string{"waba-9"})
	res, err := wa.Connect(context.Background(), nil, WhatsAppConnectInput{Code: "good-code"})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := wa.Register(context.Background(), nil, res.Credential.ID, "222", "12345"); err == nil {
		t.Fatal("5-digit pin accepted")
	}
	if err := wa.Register(context.Background(), nil, res.Credential.ID, "999", "123456"); err == nil {
		t.Fatal("phone number from another account accepted")
	}
	if err := wa.Register(context.Background(), nil, res.Credential.ID, "222", "123456"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if !strings.Contains(strings.Join(*calls, ","), "POST /v23.0/222/register") {
		t.Fatalf("register not called: %v", *calls)
	}
}
