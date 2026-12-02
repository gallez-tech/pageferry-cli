package command

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gallez-tech/pageferry-cli/internal/state"
)

func meServer(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		hits.Add(1)
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"accountId":"a","accountName":"Account","apiKeyId":"k","apiKeyName":"Key"}`))
	}))
}

func TestSavedKeyIsNotSentToAnotherServer(t *testing.T) {
	var issuer, other atomic.Int32
	issuerServer, otherServer := meServer(t, &issuer), meServer(t, &other)
	defer issuerServer.Close()
	defer otherServer.Close()

	app, _, _ := testApp(t, "")
	if err := app.store.SaveCredentials(state.Credentials{APIKey: "pf_saved", APIURL: issuerServer.URL}); err != nil {
		t.Fatal(err)
	}
	err := app.Run(context.Background(), []string{"whoami", "--api-url", otherServer.URL})
	if err == nil || !strings.Contains(err.Error(), "belongs to "+issuerServer.URL) {
		t.Fatalf("error = %v", err)
	}
	app.getenv = func(name string) string {
		if name == "PAGEFERRY_API_URL" {
			return otherServer.URL
		}
		return ""
	}
	if err := app.Run(context.Background(), []string{"whoami"}); err == nil {
		t.Fatal("expected the environment override to be refused")
	}
	if other.Load() != 0 {
		t.Fatalf("other server received %d requests", other.Load())
	}

	app.getenv = func(string) string { return "" }
	if err := app.Run(context.Background(), []string{"whoami"}); err != nil {
		t.Fatalf("issuing server: %v", err)
	}
	if issuer.Load() != 1 {
		t.Fatalf("issuer requests = %d", issuer.Load())
	}
}

func TestLegacyKeyStaysWithItsSavedServer(t *testing.T) {
	var hits atomic.Int32
	server := meServer(t, &hits)
	defer server.Close()
	app, _, _ := testApp(t, "")
	_ = app.store.SaveCredentials(state.Credentials{APIKey: "pf_saved"})
	if err := app.Run(context.Background(), []string{"whoami", "--api-url", server.URL}); err == nil {
		t.Fatal("a key saved without an origin belongs to the default server")
	}
	if hits.Load() != 0 {
		t.Fatalf("requests = %d", hits.Load())
	}
}

func TestEnvironmentKeyMayTargetAnyServer(t *testing.T) {
	var hits atomic.Int32
	server := meServer(t, &hits)
	defer server.Close()
	app, _, _ := testApp(t, "")
	_ = app.store.SaveCredentials(state.Credentials{APIKey: "pf_saved", APIURL: "https://p.rgf.sh"})
	app.getenv = func(name string) string {
		if name == "PAGEFERRY_API_KEY" {
			return "pf_env"
		}
		return ""
	}
	if err := app.Run(context.Background(), []string{"whoami", "--api-url", server.URL}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("requests = %d", hits.Load())
	}
}

func TestAuthSetRecordsTheEnvironmentServer(t *testing.T) {
	app, _, _ := testApp(t, "")
	app.getenv = func(name string) string {
		if name == "PAGEFERRY_API_URL" {
			return "https://pages.example"
		}
		return ""
	}
	if err := app.Run(context.Background(), []string{"auth", "set", "pf_self_hosted"}); err != nil {
		t.Fatal(err)
	}
	if got := app.store.LoadCredentials().APIURL; got != "https://pages.example" {
		t.Fatalf("credentials origin = %q", got)
	}
	if got := app.store.LoadConfig().APIURL; got != "https://pages.example" {
		t.Fatalf("config origin = %q", got)
	}
}
