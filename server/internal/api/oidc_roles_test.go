package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/api"
	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
)

func TestOIDCRoleMappingAndAccessOnEveryLogin(t *testing.T) {
	ctx := context.Background()
	idp := newMockOIDCProvider(t, "role-client")
	cfg := &config.Config{DatabaseURL: config.TestDatabaseURL(t), SessionTTLHours: 24, LocalLoginEnabled: true, OIDC: config.OIDCConfig{
		Enabled: true, AutoProvision: true, IdentityPolicy: "verified_email", EmailAuthority: "provider_verified", IssuerURL: idp.issuer,
		ClientID: idp.clientID, ClientSecret: "secret", RedirectURL: "http://example.com/api/v1/auth/oidc/callback",
		Scopes: []string{"openid", "email"}, DefaultRole: "viewer", ProviderName: "Test",
		RoleMappingClaim: "roles", RoleMapping: map[string]string{"operator": "operator", "admin": "admin"},
		AccessPolicyClaim: "roles", AccessAllowedValues: []string{"operator", "admin"},
	}}
	cfg.Metrics.Enabled = true
	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := api.New(ctx, cfg, st, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	handler := srv.Router(nil)
	subject := uuid.NewString()
	email := uuid.NewString() + "@example.com"
	login := func(roles any) *http.Response {
		state, nonce, _, cookies := startOIDCLogin(t, handler)
		idp.pending["test-code"] = mockOIDCPending{nonce: nonce, sub: subject, email: email, name: "Mapped", tokenOverrides: map[string]any{"roles": roles}}
		return completeOIDCCallback(t, handler, cookies, state).Result()
	}
	first := login([]string{"operator"})
	if first.Header.Get("Location") != "/licenses" {
		t.Fatalf("first login: %s", first.Header.Get("Location"))
	}
	user, err := st.GetUserByEmail(ctx, email)
	if err != nil || user == nil || user.Role != store.RoleOperator {
		t.Fatalf("mapped user: %+v, %v", user, err)
	}
	defer st.DeleteUser(ctx, user.ID) //nolint:errcheck
	if _, err = st.UpdateUser(ctx, user.ID, user.Email, user.Name, store.RoleViewer); err != nil {
		t.Fatal(err)
	}
	again := login([]string{"admin"})
	if again.Header.Get("Location") != "/licenses" {
		t.Fatalf("second login: %s", again.Header.Get("Location"))
	}
	user, err = st.GetUserByID(ctx, user.ID)
	if err != nil || user.Role != store.RoleViewer {
		t.Fatalf("manual role changed: %+v, %v", user, err)
	}
	denied := login([]any{"admin", nil})
	if denied.Header.Get("Location") == "/licenses" || findCookie(denied.Cookies(), auth.SessionCookieName) != nil {
		t.Fatal("malformed access claim created session")
	}
	unknown := httptest.NewRecorder()
	handler.ServeHTTP(unknown, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/unconfigured-provider/callback", nil))
	scrape := httptest.NewRecorder()
	srv.MetricsHandler().ServeHTTP(scrape, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	metrics := scrape.Body.String()
	for _, want := range []string{`openlicensd_oidc_flows_started_total{provider="default",purpose="login"} 3`, `openlicensd_oidc_callbacks_total{outcome="login",provider="default"} 2`, `openlicensd_oidc_callbacks_total{outcome="failure",provider="default"} 1`} {
		if !strings.Contains(metrics, want) {
			t.Fatalf("missing metric %q", want)
		}
	}
	if strings.Contains(metrics, email) || strings.Contains(metrics, subject) || strings.Contains(metrics, "unconfigured-provider") {
		t.Fatal("identity data leaked into metrics")
	}
}
