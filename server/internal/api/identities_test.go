package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/api"
	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"
)

func TestOIDCIdentityLinkingFlow(t *testing.T) {
	first := newMockOIDCProviderWithTLS(t, "first-client", true)
	second := newMockOIDCProvider(t, "second-client")
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, first.server.Client())
	tenant := uuid.NewString()
	databaseURL := config.TestDatabaseURL(t)
	adminConn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer adminConn.Close(ctx) //nolint:errcheck
	schema := "linkmigration_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = adminConn.Exec(ctx, `CREATE SCHEMA `+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer adminConn.Exec(ctx, `DROP SCHEMA `+pgx.Identifier{schema}.Sanitize()+` CASCADE`) //nolint:errcheck
	dbURL, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	dbQuery := dbURL.Query()
	dbQuery.Set("search_path", schema)
	dbURL.RawQuery = dbQuery.Encode()
	cfg := &config.Config{DatabaseURL: dbURL.String(), SessionTTLHours: 24, LocalLoginEnabled: true, OIDC: config.OIDCConfig{Enabled: true, Providers: []config.OIDCConfig{
		{ID: "first", Enabled: true, ProviderName: "First", ProviderType: "generic", IssuerURL: first.issuer, ClientID: first.clientID, ClientSecret: "secret", RedirectURL: "http://example.com/api/v1/auth/oidc/first/callback", Scopes: []string{"openid", "email"}, IdentityPolicy: "verified_email", EmailAuthority: "provider_verified", DefaultRole: "viewer", AutoProvision: true},
		{ID: "second", Enabled: true, ProviderName: "Second", ProviderType: "entra", TenantID: tenant, IssuerURL: second.issuer, ClientID: second.clientID, ClientSecret: "secret", RedirectURL: "http://example.com/api/v1/auth/oidc/second/callback", Scopes: []string{"openid", "email"}, IdentityPolicy: "trusted_issuer", EmailAuthority: "none", DefaultRole: "viewer", AutoProvision: true, RoleMappingClaim: "roles", RoleMapping: map[string]string{"admin": "admin"}},
	}}}
	cfg.Metrics.Enabled = true
	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	subject := "existing-" + uuid.NewString()
	email := "linked-" + uuid.NewString() + "@example.com"
	user, err := st.CreateUser(ctx, email, "Existing", nil, store.RoleOperator, store.AuthProviderOIDC, &subject)
	if err != nil {
		t.Fatal(err)
	}
	migrationConn, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer migrationConn.Close(ctx) //nolint:errcheck
	if _, err = migrationConn.Exec(ctx, `INSERT INTO legacy_oidc_identities_pending(user_id,subject) VALUES ($1,$2)`, user.ID, subject); err != nil {
		t.Fatal(err)
	}
	if migrated, err := st.MigrateLegacyOIDC(ctx, first.issuer); err != nil || migrated != 1 {
		t.Fatalf("legacy migration: %d %v", migrated, err)
	}
	if _, err = st.MigrateLegacyOIDC(ctx, ""); err != nil {
		t.Fatalf("remove migration setting: %v", err)
	}
	srv, err := api.New(ctx, cfg, st, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	handler := srv.Router(nil)
	start := httptest.NewRecorder()
	handler.ServeHTTP(start, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/first/login", nil))
	state, nonce, _ := oidcLoginParams(t, start)
	first.setPending("test-code", nonce, subject, email, "Existing", "")
	callback := func(path, state string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path+"?code=test-code&state="+url.QueryEscape(state), nil).WithContext(ctx)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	signedIn := callback("/api/v1/auth/oidc/first/callback", state, start.Result().Cookies())
	if signedIn.Header().Get("Location") != "/licenses" {
		t.Fatalf("initial login: %s", signedIn.Header().Get("Location"))
	}
	sessionCookies := signedIn.Result().Cookies()
	if rec := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/second/link", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated link=%d", rec.Code)
	}
	noCSRF := httptest.NewRequest(http.MethodPost, "/api/v1/auth/identities/second/link", nil)
	for _, c := range sessionCookies {
		noCSRF.AddCookie(c)
	}
	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, noCSRF)
	if denied.Code == http.StatusOK {
		t.Fatal("link without CSRF accepted")
	}
	begin := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/second/link", nil, sessionCookies)
	if begin.Code != http.StatusOK {
		t.Fatalf("start linking=%d %s", begin.Code, begin.Body.String())
	}
	var body struct {
		URL string `json:"authorization_url"`
	}
	if err = json.Unmarshal(begin.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	authURL, err := url.Parse(body.URL)
	if err != nil {
		t.Fatal(err)
	}
	linkState := authURL.Query().Get("state")
	linkNonce := authURL.Query().Get("nonce")
	newSubject := "entra-" + uuid.NewString()
	second.pending["test-code"] = mockOIDCPending{nonce: linkNonce, sub: newSubject, name: "New identity", tenantID: tenant, objectID: uuid.NewString(), omitEmail: true, omitEmailVerified: true, tokenOverrides: map[string]any{"roles": []string{"admin"}}}
	wrong := callback("/api/v1/auth/oidc/first/callback", linkState, begin.Result().Cookies())
	if wrong.Header().Get("Location") == "/licenses" {
		t.Fatal("wrong provider accepted")
	}
	returned := callback("/api/v1/auth/oidc/second/callback", linkState, begin.Result().Cookies())
	redirect, err := url.Parse(returned.Header().Get("Location"))
	if err != nil || redirect.Path != "/account" {
		t.Fatalf("link callback redirect: %s", returned.Header().Get("Location"))
	}
	if findCookie(returned.Result().Cookies(), auth.SessionCookieName) != nil {
		t.Fatal("link callback created a session")
	}
	fragment, err := url.ParseQuery(redirect.Fragment)
	if err != nil {
		t.Fatal(err)
	}
	confirmation := map[string]string{"state": fragment.Get("oidc_link"), "provider": fragment.Get("provider")}
	cookies := append(append([]*http.Cookie(nil), sessionCookies...), returned.Result().Cookies()...)
	confirm := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/confirm", confirmation, cookies)
	if confirm.Code != http.StatusCreated {
		t.Fatalf("confirm=%d %s", confirm.Code, confirm.Body.String())
	}
	if replay := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/confirm", confirmation, cookies); replay.Code != http.StatusBadRequest {
		t.Fatalf("replay=%d", replay.Code)
	}
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, second.issuer, newSubject)
	if err != nil || identity == nil || identity.UserID != user.ID {
		t.Fatalf("identity=%+v err=%v", identity, err)
	}
	metricResponse := httptest.NewRecorder()
	srv.MetricsHandler().ServeHTTP(metricResponse, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(metricResponse.Body.String(), `openlicensd_oidc_callbacks_total{outcome="link",provider="second"} 1`) {
		t.Fatal("missing link callback metric")
	}
	saved, err := st.GetUserByID(ctx, user.ID)
	if err != nil || saved.Role != store.RoleOperator || saved.Email != email {
		t.Fatalf("user changed: %+v %v", saved, err)
	}
	secondStart := httptest.NewRecorder()
	handler.ServeHTTP(secondStart, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/second/login", nil))
	secondState, secondNonce, _ := oidcLoginParams(t, secondStart)
	second.pending["test-code"] = mockOIDCPending{nonce: secondNonce, sub: newSubject, name: "New identity", tenantID: tenant, objectID: uuid.NewString(), omitEmail: true, omitEmailVerified: true, tokenOverrides: map[string]any{"roles": []string{"admin"}}}
	secondSession := callback("/api/v1/auth/oidc/second/callback", secondState, secondStart.Result().Cookies())
	me := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, secondSession.Result().Cookies())
	var current struct {
		ID   uuid.UUID  `json:"id"`
		Role store.Role `json:"role"`
	}
	if err = json.Unmarshal(me.Body.Bytes(), &current); err != nil || current.ID != user.ID || current.Role != store.RoleOperator {
		t.Fatalf("linked login: %s %v", me.Body.String(), err)
	}
	removed := doJSON(t, handler, http.MethodDelete, "/api/v1/auth/identities/"+identity.ID.String(), nil, sessionCookies)
	if removed.Code != http.StatusNoContent {
		t.Fatalf("unlink=%d %s", removed.Code, removed.Body.String())
	}
	revoked := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, secondSession.Result().Cookies())
	if revoked.Code != http.StatusUnauthorized {
		t.Fatalf("identity session not revoked: %d", revoked.Code)
	}
	kept := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, sessionCookies)
	if kept.Code != http.StatusOK {
		t.Fatalf("unrelated session revoked: %d", kept.Code)
	}
	rows, total, err := st.ListAuditEvents(ctx, store.AuditEventListParams{ListParams: store.ListParams{Limit: 100}, Action: "identity.unlink"})
	if err != nil || total == 0 || len(rows) == 0 {
		t.Fatalf("audit missing: %d %v", total, err)
	}
	// An old session must reauthenticate before another sensitive operation.
	session := findCookie(sessionCookies, auth.SessionCookieName)
	sum := sha256.Sum256([]byte(session.Value))
	conn, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx) //nolint:errcheck
	if _, err = conn.Exec(ctx, `UPDATE sessions SET created_at=NOW()-interval '6 minutes' WHERE token_hash=$1`, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	stale := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/second/link", nil, sessionCookies)
	if stale.Code != http.StatusForbidden {
		t.Fatalf("old session=%d %s", stale.Code, stale.Body.String())
	}
}

func TestAdminIdentityProvisionAndUnlink(t *testing.T) {
	ctx := context.Background()
	idp := newMockOIDCProvider(t, "admin-link-client")
	handler, st := setupOIDCTestEnv(t, idp, "http://example.com/api/v1/auth/oidc/callback")
	password := "local-password"
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	adminEmail := "admin-link-" + uuid.NewString() + "@example.com"
	admin, err := st.CreateUser(ctx, adminEmail, "Admin", &hash, store.RoleAdmin, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	target, err := st.CreateUser(ctx, "target-link-"+uuid.NewString()+"@example.com", "Target", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	cookies := login(t, handler, adminEmail, password)
	subject := "subject-" + uuid.NewString()
	path := "/api/v1/users/" + target.ID.String() + "/identities"
	request := map[string]any{"provider": "default", "subject": subject, "confirm": true}
	created := doJSON(t, handler, http.MethodPost, path, request, cookies)
	if created.Code != http.StatusCreated {
		t.Fatalf("admin provision=%d %s", created.Code, created.Body.String())
	}
	var result struct {
		ID uuid.UUID `json:"id"`
	}
	if err = json.Unmarshal(created.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	identity, err := st.GetIdentityByID(ctx, result.ID)
	if err != nil || identity == nil || identity.UserID != target.ID || identity.EmailVerified != nil {
		t.Fatalf("identity=%+v err=%v", identity, err)
	}
	if duplicate := doJSON(t, handler, http.MethodPost, path, request, cookies); duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate=%d", duplicate.Code)
	}
	list := doJSON(t, handler, http.MethodGet, path, nil, cookies)
	if list.Code != http.StatusOK {
		t.Fatalf("list=%d %s", list.Code, list.Body.String())
	}
	del := doJSON(t, handler, http.MethodDelete, path+"/"+result.ID.String(), nil, cookies)
	if del.Code != http.StatusNoContent {
		t.Fatalf("admin unlink=%d %s", del.Code, del.Body.String())
	}
	saved, err := st.GetUserByID(ctx, target.ID)
	if err != nil || saved == nil || saved.Role != store.RoleViewer {
		t.Fatalf("target changed: %+v %v", saved, err)
	}
	events, total, err := st.ListAuditEvents(ctx, store.AuditEventListParams{ListParams: store.ListParams{Limit: 100}, Action: "identity.admin_link"})
	if err != nil || total == 0 || events[0].ActorUserID == nil || *events[0].ActorUserID != admin.ID {
		t.Fatalf("admin audit missing: %d %v", total, err)
	}
}
