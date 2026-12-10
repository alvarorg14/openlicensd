package api_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/api"
	"github.com/alvarorg14/openlicensd/server/internal/config"
)

func TestOIDCCallbackLogsBoundedContextWithoutCode(t *testing.T) {
	idp := newMockOIDCProvider(t, "logging-client")
	cfg := &config.Config{SessionTTLHours: 24, LocalLoginEnabled: true, OIDC: config.OIDCConfig{Enabled: true, Providers: []config.OIDCConfig{{ID: "example", Enabled: true, IssuerURL: idp.issuer, ClientID: idp.clientID, ClientSecret: "private-client-secret-value", RedirectURL: "http://example.com/api/v1/auth/oidc/example/callback", Scopes: []string{"openid"}}}}}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	srv, err := api.New(context.Background(), cfg, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/example/callback?state=bad&code=private-authorization-code", nil)
	rec := httptest.NewRecorder()
	srv.Router(nil).ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login?error=sso_failed" {
		t.Fatalf("status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	text := logs.String()
	for _, value := range []string{`"provider_id":"example"`, `"operation":"callback"`, `"reason":"state_missing"`, `"request_id":`} {
		if !strings.Contains(text, value) {
			t.Fatalf("missing %s in %s", value, text)
		}
	}
	if strings.Contains(text, "private-authorization-code") || strings.Contains(text, "private-client-secret-value") {
		t.Fatal("sensitive value appeared in logs")
	}
}
