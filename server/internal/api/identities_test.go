package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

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
	product, err := st.CreateProduct(ctx, "Existing product", "existing-product", nil)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := st.CreatePolicy(ctx, product.ID, "Existing policy", nil, nil, store.ExpirationOnCreation, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	license, err := st.CreateLicense(ctx, "Existing license", "existing-license-hash", "prefix", product.ID, policy.ID, nil, nil, &user.ID)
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
	replicaStore, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer replicaStore.Close()
	replica, err := api.New(ctx, cfg, replicaStore, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	replicaHandler := replica.Router(nil)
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
		replicaHandler.ServeHTTP(rec, req)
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
	if rec := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/second/link", nil, sessionCookies); rec.Code != http.StatusForbidden {
		t.Fatalf("recent application session bypassed reauthentication: %d", rec.Code)
	}
	initialIdentity, err := st.GetIdentityByIssuerAndSubject(ctx, first.issuer, subject)
	if err != nil || initialIdentity == nil {
		t.Fatalf("initial identity: %+v %v", initialIdentity, err)
	}
	sessionCookie := findCookie(sessionCookies, auth.SessionCookieName)
	sessionHash := sha256.Sum256([]byte(sessionCookie.Value))
	activeSession, err := st.GetSessionByTokenHash(ctx, hex.EncodeToString(sessionHash[:]))
	if err != nil || activeSession == nil {
		t.Fatalf("session: %+v %v", activeSession, err)
	}
	if err = st.GrantOIDCReauthentication(ctx, user.ID, activeSession.ID, initialIdentity.ID, store.ReauthIdentityLink, time.Now()); err != nil {
		t.Fatal(err)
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
	preview := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/preview", confirmation, cookies)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), "New identity") {
		t.Fatalf("preview=%d %s", preview.Code, preview.Body.String())
	}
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
	replica.MetricsHandler().ServeHTTP(metricResponse, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(metricResponse.Body.String(), `openlicensd_oidc_callbacks_total{outcome="link",provider="second"} 1`) {
		t.Fatal("missing link callback metric")
	}
	saved, err := st.GetUserByID(ctx, user.ID)
	if err != nil || saved.Role != store.RoleOperator || saved.Email != email {
		t.Fatalf("user changed: %+v %v", saved, err)
	}
	preserved, err := st.GetLicenseByID(ctx, license.ID)
	if err != nil || preserved == nil || preserved.CreatedBy == nil || *preserved.CreatedBy != user.ID || preserved.ProductID != product.ID || preserved.PolicyID != policy.ID {
		t.Fatalf("license changed during linking: %+v err=%v", preserved, err)
	}
	secondStart := httptest.NewRecorder()
	handler.ServeHTTP(secondStart, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/second/login", nil))
	secondState, secondNonce, _ := oidcLoginParams(t, secondStart)
	second.pending["test-code"] = mockOIDCPending{nonce: secondNonce, sub: newSubject, name: "New identity", tenantID: tenant, objectID: uuid.NewString(), omitEmail: true, omitEmailVerified: true, tokenOverrides: map[string]any{"roles": []string{"admin"}}}
	secondSession := callback("/api/v1/auth/oidc/second/callback", secondState, secondStart.Result().Cookies())
	me := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, secondSession.Result().Cookies())
	var current struct {
		ID                    uuid.UUID  `json:"id"`
		Role                  store.Role `json:"role"`
		SessionAuthentication struct {
			Type       string    `json:"type"`
			ProviderID string    `json:"provider_id"`
			IdentityID uuid.UUID `json:"identity_id"`
		} `json:"session_authentication"`
	}
	if err = json.Unmarshal(me.Body.Bytes(), &current); err != nil || current.ID != user.ID || current.Role != store.RoleOperator {
		t.Fatalf("linked login: %s %v", me.Body.String(), err)
	}
	if current.SessionAuthentication.Type != "oidc" || current.SessionAuthentication.ProviderID != "second" || current.SessionAuthentication.IdentityID != identity.ID {
		t.Fatalf("session authentication: %+v", current.SessionAuthentication)
	}
	// Cancelling a verified identity must consume the transaction without
	// creating an association, and it cannot later be confirmed.
	if err = st.GrantOIDCReauthentication(ctx, user.ID, activeSession.ID, initialIdentity.ID, store.ReauthIdentityLink, time.Now()); err != nil {
		t.Fatal(err)
	}
	cancelStart := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/second/link", nil, sessionCookies)
	if cancelStart.Code != http.StatusOK {
		t.Fatalf("start cancel flow=%d %s", cancelStart.Code, cancelStart.Body.String())
	}
	if err = json.Unmarshal(cancelStart.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	cancelURL, err := url.Parse(body.URL)
	if err != nil {
		t.Fatal(err)
	}
	cancelSubject := "cancel-" + uuid.NewString()
	second.pending["test-code"] = mockOIDCPending{nonce: cancelURL.Query().Get("nonce"), sub: cancelSubject, name: "Cancelled", tenantID: tenant, objectID: uuid.NewString(), omitEmail: true, omitEmailVerified: true}
	cancelCallback := callback("/api/v1/auth/oidc/second/callback", cancelURL.Query().Get("state"), cancelStart.Result().Cookies())
	cancelRedirect, err := url.Parse(cancelCallback.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	cancelFragment, err := url.ParseQuery(cancelRedirect.Fragment)
	if err != nil {
		t.Fatal(err)
	}
	cancelRequest := map[string]string{"state": cancelFragment.Get("oidc_link"), "provider": cancelFragment.Get("provider")}
	cancelCookies := append(append([]*http.Cookie(nil), sessionCookies...), cancelCallback.Result().Cookies()...)
	if rec := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/cancel", cancelRequest, cancelCookies); rec.Code != http.StatusNoContent {
		t.Fatalf("cancel=%d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/confirm", cancelRequest, cancelCookies); rec.Code != http.StatusBadRequest {
		t.Fatalf("confirm after cancel=%d", rec.Code)
	}
	if cancelled, err := st.GetIdentityByIssuerAndSubject(ctx, second.issuer, cancelSubject); err != nil || cancelled != nil {
		t.Fatalf("cancelled identity=%+v err=%v", cancelled, err)
	}
	// An identity revoked after the provider callback remains blocked when the
	// pending confirmation is submitted.
	if err = st.GrantOIDCReauthentication(ctx, user.ID, activeSession.ID, initialIdentity.ID, store.ReauthIdentityLink, time.Now()); err != nil {
		t.Fatal(err)
	}
	revokedSubject := "inflight-" + uuid.NewString()
	reserved, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: user.ID, ProviderID: "second", Issuer: second.issuer, Subject: revokedSubject})
	if err != nil {
		t.Fatal(err)
	}
	revokedStart := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/second/link", nil, sessionCookies)
	if revokedStart.Code != http.StatusOK {
		t.Fatalf("start revoked flow=%d %s", revokedStart.Code, revokedStart.Body.String())
	}
	if err = json.Unmarshal(revokedStart.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	revokedURL, err := url.Parse(body.URL)
	if err != nil {
		t.Fatal(err)
	}
	second.pending["test-code"] = mockOIDCPending{nonce: revokedURL.Query().Get("nonce"), sub: revokedSubject, name: "Revoked", tenantID: tenant, objectID: uuid.NewString(), omitEmail: true, omitEmailVerified: true}
	revokedCallback := callback("/api/v1/auth/oidc/second/callback", revokedURL.Query().Get("state"), revokedStart.Result().Cookies())
	revokedRedirect, err := url.Parse(revokedCallback.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	revokedFragment, err := url.ParseQuery(revokedRedirect.Fragment)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = migrationConn.Exec(ctx, `UPDATE user_identities SET state='revoked' WHERE id=$1`, reserved.ID); err != nil {
		t.Fatal(err)
	}
	revokedRequest := map[string]string{"state": revokedFragment.Get("oidc_link"), "provider": revokedFragment.Get("provider")}
	revokedCookies := append(append([]*http.Cookie(nil), sessionCookies...), revokedCallback.Result().Cookies()...)
	if rec := doJSON(t, handler, http.MethodPost, "/api/v1/auth/identities/confirm", revokedRequest, revokedCookies); rec.Code != http.StatusConflict {
		t.Fatalf("confirm revoked identity=%d %s", rec.Code, rec.Body.String())
	}
	if err = st.GrantOIDCReauthentication(ctx, user.ID, activeSession.ID, initialIdentity.ID, store.ReauthIdentityUnlink, time.Now()); err != nil {
		t.Fatal(err)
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
	reauthenticate := func() {
		t.Helper()
		resp := doJSON(t, handler, http.MethodPost, "/api/v1/auth/reauthenticate", map[string]string{"password": password, "scope": store.ReauthIdentityAdmin}, cookies)
		if resp.Code != http.StatusNoContent {
			t.Fatalf("reauthentication=%d %s", resp.Code, resp.Body.String())
		}
	}
	reauthenticate()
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
	reauthenticate()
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
	reservations := doJSON(t, handler, http.MethodGet, "/api/v1/identities", nil, cookies)
	if reservations.Code != http.StatusOK || !strings.Contains(reservations.Body.String(), result.ID.String()) {
		t.Fatalf("identity reservation list=%d %s", reservations.Code, reservations.Body.String())
	}
	transition := "/api/v1/identities/" + result.ID.String() + "/"
	if withoutProof := doJSON(t, handler, http.MethodPost, transition+"revoke", map[string]bool{"confirm": true}, cookies); withoutProof.Code != http.StatusForbidden {
		t.Fatalf("revocation without proof=%d", withoutProof.Code)
	}
	reauthenticate()
	if withoutConfirm := doJSON(t, handler, http.MethodPost, transition+"revoke", map[string]bool{"confirm": false}, cookies); withoutConfirm.Code != http.StatusBadRequest {
		t.Fatalf("revocation without confirmation=%d", withoutConfirm.Code)
	}
	if revoke := doJSON(t, handler, http.MethodPost, transition+"revoke", map[string]bool{"confirm": true}, cookies); revoke.Code != http.StatusNoContent {
		t.Fatalf("revoke=%d %s", revoke.Code, revoke.Body.String())
	}
	if reuse := doJSON(t, handler, http.MethodPost, transition+"restore", map[string]bool{"confirm": true}, cookies); reuse.Code != http.StatusForbidden {
		t.Fatalf("reused proof=%d", reuse.Code)
	}
	reauthenticate()
	if restore := doJSON(t, handler, http.MethodPost, transition+"restore", map[string]bool{"confirm": true}, cookies); restore.Code != http.StatusNoContent {
		t.Fatalf("restore=%d %s", restore.Code, restore.Body.String())
	}
	reauthenticate()
	if revoke := doJSON(t, handler, http.MethodPost, transition+"revoke", map[string]bool{"confirm": true}, cookies); revoke.Code != http.StatusNoContent {
		t.Fatalf("second revoke=%d %s", revoke.Code, revoke.Body.String())
	}
	reauthenticate()
	if release := doJSON(t, handler, http.MethodPost, transition+"release", map[string]bool{"confirm": true}, cookies); release.Code != http.StatusNoContent {
		t.Fatalf("release=%d %s", release.Code, release.Body.String())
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

func TestOIDCReauthenticationRequiresFreshSignedAuthTime(t *testing.T) {
	idp := newMockOIDCProvider(t, "reauth-client")
	handler, _ := setupOIDCTestEnv(t, idp, "http://example.com/api/v1/auth/oidc/callback")
	subject := "reauth-" + uuid.NewString()
	email := "reauth-" + uuid.NewString() + "@example.com"
	state, nonce, challenge, loginCookies := startOIDCLogin(t, handler)
	idp.pending["test-code"] = mockOIDCPending{nonce: nonce, sub: subject, email: email, challenge: challenge}
	signedIn := completeOIDCCallback(t, handler, loginCookies, state)
	if signedIn.Header().Get("Location") != "/licenses" {
		t.Fatalf("initial login: %s", signedIn.Header().Get("Location"))
	}
	cookies := signedIn.Result().Cookies()
	scope := store.ReauthIdentityLink
	status := func() bool {
		t.Helper()
		rec := doJSON(t, handler, http.MethodGet, "/api/v1/auth/reauthenticate?scope="+url.QueryEscape(scope), nil, cookies)
		var out struct {
			Verified bool `json:"verified"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("status=%d %s", rec.Code, rec.Body.String())
		}
		return out.Verified
	}
	if status() {
		t.Fatal("normal OIDC login granted fresh assurance")
	}
	cases := []struct {
		name     string
		authTime any
		subject  string
		valid    bool
	}{
		{"missing", nil, subject, false}, {"stale", time.Now().Add(-10 * time.Minute).Unix(), subject, false}, {"before request", time.Now().Add(-2 * time.Minute).Unix(), subject, false}, {"future", time.Now().Add(5 * time.Minute).Unix(), subject, false}, {"string", fmt.Sprint(time.Now().Unix()), subject, false}, {"wrong subject", time.Now().Unix(), "another-subject", false}, {"fresh", time.Now().Unix(), subject, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := doJSON(t, handler, http.MethodPost, "/api/v1/auth/reauthenticate/default", map[string]string{"scope": scope, "return_to": "/account"}, cookies)
			if start.Code != http.StatusOK {
				t.Fatalf("start=%d %s", start.Code, start.Body.String())
			}
			var body struct {
				URL string `json:"authorization_url"`
			}
			if err := json.Unmarshal(start.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(body.URL)
			if err != nil {
				t.Fatal(err)
			}
			if u.Query().Get("max_age") != "0" || u.Query().Get("prompt") != "login" {
				t.Fatalf("missing fresh authentication request: %s", body.URL)
			}
			overrides := map[string]any{}
			if tc.authTime != nil {
				overrides["auth_time"] = tc.authTime
			}
			idp.pending["test-code"] = mockOIDCPending{nonce: u.Query().Get("nonce"), sub: tc.subject, email: email, challenge: u.Query().Get("code_challenge"), tokenOverrides: overrides}
			result := completeOIDCCallback(t, handler, start.Result().Cookies(), u.Query().Get("state"))
			if got := strings.Contains(result.Header().Get("Location"), "reauth=success"); got != tc.valid {
				t.Fatalf("callback=%s", result.Header().Get("Location"))
			}
			if status() != tc.valid {
				t.Fatalf("verified status does not match %v", tc.valid)
			}
			if tc.valid {
				other := doJSON(t, handler, http.MethodGet, "/api/v1/auth/reauthenticate?scope="+url.QueryEscape(store.ReauthIdentityAdmin), nil, cookies)
				if !strings.Contains(other.Body.String(), `"verified":false`) {
					t.Fatalf("scope leaked: %s", other.Body.String())
				}
				replay := completeOIDCCallback(t, handler, start.Result().Cookies(), u.Query().Get("state"))
				if strings.Contains(replay.Header().Get("Location"), "reauth=success") {
					t.Fatal("replayed reauthentication accepted")
				}
			}
		})
	}
}
