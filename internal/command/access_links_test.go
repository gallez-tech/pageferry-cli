package command

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gallez-tech/pageferry-cli/internal/api"
	"github.com/gallez-tech/pageferry-cli/internal/state"
)

func linkTestApp(t *testing.T, handler http.HandlerFunc) (*App, *bytes.Buffer) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	app, out, _ := testApp(t, "")
	_ = app.store.SaveConfig(state.Config{APIURL: server.URL})
	_ = app.store.SaveCredentials(state.Credentials{APIKey: "pf_saved"})
	return app, out
}

func TestAccessLinkModePrintsPrivateLink(t *testing.T) {
	var access api.DraftAccessRequest
	app, out := linkTestApp(t, func(response http.ResponseWriter, request *http.Request) {
		_ = json.NewDecoder(request.Body).Decode(&access)
		response.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(response).Encode(map[string]any{
			"ok": true, "draftId": "abc123def456", "accessMode": "link",
			"accessUrl":          "https://p-abc123def456.rgf.sh/__pageferry/login?token=t",
			"accessUrlExpiresAt": "2036-09-03T12:00:00.000Z",
		})
	})
	if err := app.Run(context.Background(), []string{"access", "abc123def456", "--link"}); err != nil {
		t.Fatal(err)
	}
	if access.Mode != "link" {
		t.Fatalf("access = %#v", access)
	}
	if got := out.String(); !strings.Contains(got, "Private link: https://p-abc123def456.rgf.sh/__pageferry/login?token=t") || !strings.Contains(got, "Link expires: 2036-09-03T12:00:00Z") {
		t.Fatalf("output = %q", got)
	}
}

func TestAccessEmailDomainAndInvite(t *testing.T) {
	var access api.DraftAccessRequest
	app, out := linkTestApp(t, func(response http.ResponseWriter, request *http.Request) {
		_ = json.NewDecoder(request.Body).Decode(&access)
		response.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(response).Encode(map[string]any{
			"ok": true, "draftId": "abc123def456", "accessMode": "email",
			"accessEmails": []string{"@team.example", "bob@example.com"},
			"invitations":  map[string]any{"sent": []string{"bob@example.com"}, "skipped": []string{"@team.example"}, "failed": []any{}},
		})
	})
	if err := app.Run(context.Background(), []string{"access", "abc123def456", "--email", "@Team.Example", "--email", "bob@example.com", "--invite"}); err != nil {
		t.Fatal(err)
	}
	if !access.Invite || strings.Join(access.Emails, ",") != "@team.example,bob@example.com" {
		t.Fatalf("access = %#v", access)
	}
	if got := out.String(); !strings.Contains(got, "Invitations sent: bob@example.com") || !strings.Contains(got, "Not invited (domains): @team.example") {
		t.Fatalf("output = %q", got)
	}
}

func TestAccessRejectsBadDomainAndInviteWithoutEmail(t *testing.T) {
	app, _, _ := testApp(t, "")
	if err := app.Run(context.Background(), []string{"access", "abc123def456", "--email", "@nodot"}); err == nil || !strings.Contains(err.Error(), "invalid access email or domain") {
		t.Fatalf("domain error = %v", err)
	}
	if err := app.Run(context.Background(), []string{"access", "abc123def456", "--link", "--invite"}); err == nil {
		t.Fatal("expected an error for --invite without --email")
	}
	if err := app.Run(context.Background(), []string{"access", "abc123def456", "--link", "--public"}); err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("conflict error = %v", err)
	}
}

func TestLinkCommandRequestsPreauthenticatedLink(t *testing.T) {
	var gotPath string
	var body api.AccessLinkRequest
	app, out := linkTestApp(t, func(response http.ResponseWriter, request *http.Request) {
		gotPath = request.URL.Path
		_ = json.NewDecoder(request.Body).Decode(&body)
		response.Header().Set("Content-Type", "application/json")
		response.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(response).Encode(map[string]any{
			"ok": true, "draftId": "abc123def456", "accessMode": "password",
			"url": "https://p-abc123def456.rgf.sh/__pageferry/login?token=x", "expiresAt": "2026-09-05T12:00:00.000Z",
		})
	})
	if err := app.Run(context.Background(), []string{"link", "abc123def456", "--expires", "2d", "--path", "/slides/"}); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/drafts/abc123def456/links" || body.ExpiresIn != 2*86400 || body.Path != "/slides/" {
		t.Fatalf("path = %q body = %#v", gotPath, body)
	}
	if got := out.String(); !strings.Contains(got, "Private link: https://p-abc123def456.rgf.sh/__pageferry/login?token=x") || !strings.Contains(got, "Link expires: 2026-09-05T12:00:00Z") {
		t.Fatalf("output = %q", got)
	}
}

func TestParseLinkDuration(t *testing.T) {
	for raw, want := range map[string]int64{"30m": 1800, "12h": 43200, "7d": 604800, "1y": 31536000, "10y": 315360000, "3650d": 315360000} {
		got, err := parseLinkDuration(raw)
		if err != nil || got != want {
			t.Errorf("parseLinkDuration(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"30s", "0d", "11y", "3651d", "1w", "soon"} {
		if _, err := parseLinkDuration(raw); err == nil {
			t.Errorf("parseLinkDuration(%q) should fail", raw)
		}
	}
}
