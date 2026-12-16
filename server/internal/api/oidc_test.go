package api_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/api"
	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	appoidc "github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/go-jose/go-jose/v4"
	josejwt "github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
)

type mockOIDCProvider struct {
	server         *httptest.Server
	issuer         string
	key            *rsa.PrivateKey
	kid            string
	keyMu          sync.RWMutex
	clientID       string
	expectedSecret string
	pending        map[string]mockOIDCPending
}

type mockOIDCPending struct {
	nonce             string
	sub               string
	email             string
	name              string
	picture           string
	emailVerified     *bool
	omitEmailVerified bool
	tenantID          string
	objectID          string
	omitEmail         bool
	omitSubject       bool
	tokenOverrides    map[string]any
	invalidSignature  bool
	challenge         string
}

func newMockOIDCProvider(t *testing.T, clientID string) *mockOIDCProvider {
	return newMockOIDCProviderWithTLS(t, clientID, false)
}

func newMockOIDCProviderWithTLS(t *testing.T, clientID string, useTLS bool) *mockOIDCProvider {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	m := &mockOIDCProvider{
		key:      key,
		kid:      "test-key",
		clientID: clientID,
		pending:  make(map[string]mockOIDCPending),
	}

	mux := http.NewServeMux()
	if useTLS {
		m.server = httptest.NewTLSServer(mux)
	} else {
		m.server = httptest.NewServer(mux)
	}
	m.issuer = m.server.URL

	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                m.issuer,
			"authorization_endpoint":                m.issuer + "/authorize",
			"token_endpoint":                        m.issuer + "/token",
			"jwks_uri":                              m.issuer + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})

	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		m.keyMu.RLock()
		jwk := jose.JSONWebKey{Key: &m.key.PublicKey, KeyID: m.kid, Use: "sig", Algorithm: string(jose.RS256)}
		m.keyMu.RUnlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []jose.JSONWebKey{jwk}})
	})

	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		redirectURI := r.URL.Query().Get("redirect_uri")
		state := r.URL.Query().Get("state")
		nonce := r.URL.Query().Get("nonce")
		code := "test-code"
		m.pending[code] = mockOIDCPending{nonce: nonce}
		http.Redirect(w, r, redirectURI+"?code="+code+"&state="+url.QueryEscape(state), http.StatusFound)
	})

	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if m.expectedSecret != "" {
			id, secret, ok := r.BasicAuth()
			if !ok || id != m.clientID || secret != m.expectedSecret {
				http.Error(w, "invalid client", http.StatusUnauthorized)
				return
			}
		}
		code := r.Form.Get("code")
		pending, ok := m.pending[code]
		if !ok {
			http.Error(w, "unknown code", http.StatusBadRequest)
			return
		}
		if pending.challenge != "" {
			verifierHash := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(verifierHash[:]) != pending.challenge {
				http.Error(w, "invalid PKCE verifier", http.StatusBadRequest)
				return
			}
		}

		sub := pending.sub
		email := pending.email
		name := pending.name
		if sub == "" {
			sub = "oidc-subject"
		}
		if email == "" && !pending.omitEmail {
			email = "oidc-user@example.com"
		}
		if name == "" {
			name = "OIDC User"
		}

		idToken, err := m.signIDToken(sub, email, name, pending.picture, pending.nonce, pending.emailVerified, pending.omitEmailVerified, pending.tenantID, pending.objectID, pending.omitEmail, pending.omitSubject, pending.tokenOverrides, pending.invalidSignature)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "access-token",
			"token_type":   "Bearer",
			"expires_in":   3600,
			"id_token":     idToken,
		})
	})

	t.Cleanup(m.server.Close)
	return m
}

func (m *mockOIDCProvider) setPending(code, nonce, sub, email, name, picture string) {
	m.pending[code] = mockOIDCPending{
		nonce:   nonce,
		sub:     sub,
		email:   email,
		name:    name,
		picture: picture,
	}
}

func (m *mockOIDCProvider) signIDToken(sub, email, name, picture, nonce string, emailVerified *bool, omitEmailVerified bool, tenantID, objectID string, omitEmail, omitSubject bool, overrides map[string]any, invalidSignature bool) (string, error) {
	m.keyMu.RLock()
	defer m.keyMu.RUnlock()
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: m.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", m.kid),
	)
	if err != nil {
		return "", err
	}

	now := time.Now()
	claims := map[string]any{
		"iss":   m.issuer,
		"aud":   m.clientID,
		"sub":   sub,
		"email": email,
		"name":  name,
		"nonce": nonce,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	}
	if tenantID != "" {
		claims["tid"] = tenantID
	}
	if objectID != "" {
		claims["oid"] = objectID
	}
	if omitEmail {
		delete(claims, "email")
	}
	if omitSubject {
		delete(claims, "sub")
	}
	if !omitEmailVerified {
		verified := true
		if emailVerified != nil {
			verified = *emailVerified
		}
		claims["email_verified"] = verified
	}
	if picture != "" {
		claims["picture"] = picture
	}

	for k, v := range overrides {
		claims[k] = v
	}
	token, err := josejwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		return "", err
	}
	if invalidSignature {
		parts := strings.Split(token, ".")
		parts[2] = "AA"
		token = strings.Join(parts, ".")
	}
	return token, nil
}

func (m *mockOIDCProvider) rotateKey(t *testing.T) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	m.keyMu.Lock()
	m.key = key
	m.kid = "rotated-key"
	m.keyMu.Unlock()
}

func setupOIDCTestEnv(t *testing.T, idp *mockOIDCProvider, redirectURL string) (http.Handler, *store.Store) {
	t.Helper()

	databaseURL := config.TestDatabaseURL(t)

	cfg := &config.Config{
		Addr:              ":8080",
		DatabaseURL:       databaseURL,
		SessionTTLHours:   24,
		CookieSecure:      false,
		LocalLoginEnabled: true,
		OIDC: config.OIDCConfig{
			Enabled:        true,
			AutoProvision:  true,
			IdentityPolicy: "verified_email",
			EmailAuthority: "provider_verified",
			IssuerURL:      idp.issuer,
			ClientID:       idp.clientID,
			ClientSecret:   "client-secret",
			RedirectURL:    redirectURL,
			Scopes:         []string{"openid", "profile", "email"},
			DefaultRole:    "viewer",
			ProviderName:   "Test SSO",
		},
	}

	ctx := context.Background()
	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(st.Close)

	srv, err := api.New(ctx, cfg, st, testLogger())
	if err != nil {
		t.Fatalf("api server: %v", err)
	}
	return srv.Router(nil), st
}

func TestOIDCRoutesDisabledWhenOIDCOff(t *testing.T) {
	env := setupTestEnv(t)
	resp := doJSON(t, env.Handler, http.MethodGet, "/api/v1/auth/oidc/login", nil, nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("status=%d want 404", resp.Code)
	}
}

func TestLocalLoginDisabledReturnsForbidden(t *testing.T) {
	databaseURL := config.TestDatabaseURL(t)

	idp := newMockOIDCProvider(t, "test-client")
	redirectURL := "http://example.com/api/v1/auth/oidc/callback"

	cfg := &config.Config{
		Addr:              ":8080",
		DatabaseURL:       databaseURL,
		SessionTTLHours:   24,
		CookieSecure:      false,
		LocalLoginEnabled: false,
		OIDC: config.OIDCConfig{
			Enabled:        true,
			AutoProvision:  true,
			IdentityPolicy: "verified_email",
			EmailAuthority: "provider_verified",
			IssuerURL:      idp.issuer,
			ClientID:       idp.clientID,
			ClientSecret:   "client-secret",
			RedirectURL:    redirectURL,
			Scopes:         []string{"openid", "profile", "email"},
			DefaultRole:    "viewer",
			ProviderName:   "Test SSO",
		},
	}

	ctx := context.Background()
	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(st.Close)

	srv, err := api.New(ctx, cfg, st, testLogger())
	if err != nil {
		t.Fatalf("api server: %v", err)
	}
	handler := srv.Router(nil)
	resp := doJSON(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email":    "admin@example.com",
		"password": "password",
	}, nil)
	if resp.Code != http.StatusForbidden {
		t.Fatalf("status=%d want 403 body=%s", resp.Code, resp.Body.String())
	}
}

func TestAuthProvidersReflectsOIDCConfig(t *testing.T) {

	idp := newMockOIDCProvider(t, "providers-client")
	handler, _ := setupOIDCTestEnv(t, idp, "http://example.com/api/v1/auth/oidc/callback")

	resp := doJSON(t, handler, http.MethodGet, "/api/v1/auth/providers", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.Code, resp.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["oidc"] != true {
		t.Fatalf("oidc=%v want true", body["oidc"])
	}
	if body["oidc_name"] != "Test SSO" {
		t.Fatalf("oidc_name=%v", body["oidc_name"])
	}
}

func TestOIDCExchangeDirect(t *testing.T) {
	idp := newMockOIDCProvider(t, "exchange-client")
	ctx := context.Background()

	client, err := appoidc.New(ctx, appoidc.Config{
		IssuerURL:    idp.issuer,
		ClientID:     idp.clientID,
		ClientSecret: "client-secret",
		RedirectURL:  "http://example.com/api/v1/auth/oidc/callback",
		Scopes:       []string{"openid", "profile", "email"},
	})
	if err != nil {
		t.Fatalf("oidc client: %v", err)
	}

	idp.setPending("test-code", "test-nonce", "sub-1", "exchange@example.com", "Exchange User", "")
	_, err = client.Exchange(ctx, "test-code", "test-verifier", "test-nonce")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
}

func TestOIDCCallbackCreatesUser(t *testing.T) {
	idp := newMockOIDCProvider(t, "callback-client")
	redirectURL := "http://example.com/api/v1/auth/oidc/callback"
	handler, st := setupOIDCTestEnv(t, idp, redirectURL)

	email := fmt.Sprintf("oidc-new-%s@example.com", uuid.NewString())
	sub := "sub-" + uuid.NewString()

	loginReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login", nil)
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("login status=%d", loginRec.Code)
	}

	state, nonce, verifier := oidcLoginParams(t, loginRec)
	if state == "" || nonce == "" || verifier == "" {
		t.Fatalf("missing oidc flow cookies")
	}

	idp.setPending("test-code", nonce, sub, email, "OIDC New User", "")

	callbackURL := "/api/v1/auth/oidc/callback?code=test-code&state=" + url.QueryEscape(state)
	callbackReq := httptest.NewRequest(http.MethodGet, callbackURL, nil)
	for _, c := range loginRec.Result().Cookies() {
		callbackReq.AddCookie(c)
	}

	callbackRec := httptest.NewRecorder()
	handler.ServeHTTP(callbackRec, callbackReq)
	if callbackRec.Code != http.StatusFound {
		t.Fatalf("callback status=%d body=%s", callbackRec.Code, callbackRec.Body.String())
	}
	if loc := callbackRec.Header().Get("Location"); loc != "/licenses" {
		t.Fatalf("unexpected redirect %q", loc)
	}

	user, err := st.GetUserByEmail(context.Background(), email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if user == nil {
		t.Fatalf("expected user created")
	}
	if user.AuthProvider != store.AuthProviderOIDC {
		t.Fatalf("auth_provider=%q", user.AuthProvider)
	}
	if user.Role != store.RoleViewer {
		t.Fatalf("role=%q want viewer", user.Role)
	}

	sessionCookie := findCookie(callbackRec.Result().Cookies(), auth.SessionCookieName)
	if sessionCookie == nil {
		t.Fatalf("expected session cookie")
	}
}

func TestOIDCCallbackRejectsMissingSubject(t *testing.T) {
	idp := newMockOIDCProvider(t, "missing-subject-client")
	handler, st := setupOIDCTestEnv(t, idp, "http://example.com/api/v1/auth/oidc/callback")
	email := fmt.Sprintf("missing-sub-%s@example.com", uuid.NewString())

	login := httptest.NewRecorder()
	handler.ServeHTTP(login, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login", nil))
	state, nonce, _ := oidcLoginParams(t, login)
	idp.pending["test-code"] = mockOIDCPending{nonce: nonce, email: email, omitSubject: true}
	callback := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback?code=test-code&state="+url.QueryEscape(state), nil)
	for _, cookie := range login.Result().Cookies() {
		callback.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, callback)
	if findCookie(response.Result().Cookies(), auth.SessionCookieName) != nil {
		t.Fatal("missing subject established a session")
	}
	user, err := st.GetUserByEmail(context.Background(), email)
	if err != nil || user != nil {
		t.Fatalf("missing subject provisioned user=%+v err=%v", user, err)
	}
}

func TestOIDCCallbackRejectsAmbiguousParameters(t *testing.T) {
	idp := newMockOIDCProvider(t, "callback-parameters-client")
	handler, _ := setupOIDCTestEnv(t, idp, "http://example.com/api/v1/auth/oidc/callback")
	for _, tc := range []struct {
		name  string
		query string
	}{
		{"duplicate state", "code=test-code&state=%s&state=%s"},
		{"duplicate code", "state=%s&code=test-code&code=other"},
		{"provider error", "state=%s&error=access_denied"},
		{"error and code", "state=%s&error=access_denied&code=test-code"},
		{"duplicate error", "state=%s&error=access_denied&error=other"},
		{"wrong issuer", "state=%s&code=test-code&iss=https%%3A%%2F%%2Fevil.example"},
		{"duplicate issuer", "state=%s&code=test-code&iss=first&iss=second"},
		{"missing code", "state=%s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			login := httptest.NewRecorder()
			handler.ServeHTTP(login, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login", nil))
			state, _, _ := oidcLoginParams(t, login)
			args := []any{url.QueryEscape(state)}
			if tc.name == "duplicate state" {
				args = append(args, url.QueryEscape(state))
			}
			request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback?"+fmt.Sprintf(tc.query, args...), nil)
			for _, cookie := range login.Result().Cookies() {
				request.AddCookie(cookie)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusFound || response.Header().Get("Location") != "/login?error=sso_failed" || findCookie(response.Result().Cookies(), auth.SessionCookieName) != nil {
				t.Fatalf("ambiguous callback accepted: status=%d location=%q", response.Code, response.Header().Get("Location"))
			}
		})
	}
}

func TestOIDCLoginIgnoresUntrustedProviderConfiguration(t *testing.T) {
	idp := newMockOIDCProvider(t, "configured-client")
	redirectURL := "http://example.com/api/v1/auth/oidc/callback"
	handler, _ := setupOIDCTestEnv(t, idp, redirectURL)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login?issuer=https%3A%2F%2Fevil.example&client_id=attacker&redirect_uri=https%3A%2F%2Fevil.example%2Fcallback&scope=admin", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	location, err := url.Parse(response.Header().Get("Location"))
	if err != nil || response.Code != http.StatusFound {
		t.Fatalf("login redirect: status=%d location=%q err=%v", response.Code, response.Header().Get("Location"), err)
	}
	if location.Scheme+"://"+location.Host != idp.issuer || location.Query().Get("client_id") != idp.clientID || location.Query().Get("redirect_uri") != redirectURL || location.Query().Get("scope") != "openid profile email" {
		t.Fatalf("request changed provider configuration: %s", location)
	}
}

func TestOIDCExchangeDirect_WithPicture(t *testing.T) {
	idp := newMockOIDCProvider(t, "exchange-picture-client")
	ctx := context.Background()

	client, err := appoidc.New(ctx, appoidc.Config{
		IssuerURL:    idp.issuer,
		ClientID:     idp.clientID,
		ClientSecret: "client-secret",
		RedirectURL:  "http://example.com/api/v1/auth/oidc/callback",
		Scopes:       []string{"openid", "profile", "email"},
	})
	if err != nil {
		t.Fatalf("oidc client: %v", err)
	}

	picture := "https://lh3.googleusercontent.com/a/example-photo"
	idp.setPending("test-code", "test-nonce", "sub-1", "exchange@example.com", "Exchange User", picture)

	claims, err := client.Exchange(ctx, "test-code", "test-verifier", "test-nonce")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if claims.Picture != picture {
		t.Fatalf("picture=%q want %q", claims.Picture, picture)
	}
}

func TestOIDCExchangeIgnoresInsecurePicture(t *testing.T) {
	idp := newMockOIDCProvider(t, "exchange-insecure-picture-client")
	ctx := context.Background()

	client, err := appoidc.New(ctx, appoidc.Config{
		IssuerURL:    idp.issuer,
		ClientID:     idp.clientID,
		ClientSecret: "client-secret",
		RedirectURL:  "http://example.com/api/v1/auth/oidc/callback",
		Scopes:       []string{"openid", "profile", "email"},
	})
	if err != nil {
		t.Fatalf("oidc client: %v", err)
	}

	idp.setPending("test-code", "test-nonce", "sub-1", "exchange@example.com", "Exchange User", "http://example.com/photo.jpg")

	claims, err := client.Exchange(ctx, "test-code", "test-verifier", "test-nonce")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if claims.Picture != "" {
		t.Fatalf("picture=%q want empty for insecure url", claims.Picture)
	}
}

func TestOIDCCallbackStoresPictureURL(t *testing.T) {
	idp := newMockOIDCProvider(t, "callback-picture-client")
	redirectURL := "http://example.com/api/v1/auth/oidc/callback"
	handler, st := setupOIDCTestEnv(t, idp, redirectURL)

	email := fmt.Sprintf("oidc-picture-%s@example.com", uuid.NewString())
	sub := "sub-" + uuid.NewString()
	picture := "https://lh3.googleusercontent.com/a/callback-photo"

	loginReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login", nil)
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("login status=%d", loginRec.Code)
	}

	state, nonce, verifier := oidcLoginParams(t, loginRec)
	if state == "" || nonce == "" || verifier == "" {
		t.Fatalf("missing oidc flow cookies")
	}

	idp.setPending("test-code", nonce, sub, email, "OIDC Picture User", picture)

	callbackURL := "/api/v1/auth/oidc/callback?code=test-code&state=" + url.QueryEscape(state)
	callbackReq := httptest.NewRequest(http.MethodGet, callbackURL, nil)
	for _, c := range loginRec.Result().Cookies() {
		callbackReq.AddCookie(c)
	}

	callbackRec := httptest.NewRecorder()
	handler.ServeHTTP(callbackRec, callbackReq)
	if callbackRec.Code != http.StatusFound {
		t.Fatalf("callback status=%d body=%s", callbackRec.Code, callbackRec.Body.String())
	}

	user, err := st.GetUserByEmail(context.Background(), email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if user == nil {
		t.Fatalf("expected user created")
	}
	if user.PictureURL == nil || *user.PictureURL != picture {
		t.Fatalf("picture_url=%v want %q", user.PictureURL, picture)
	}

	sessionCookies := callbackRec.Result().Cookies()
	meResp := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, sessionCookies)
	if meResp.Code != http.StatusOK {
		t.Fatalf("me status=%d body=%s", meResp.Code, meResp.Body.String())
	}

	var me map[string]any
	if err := json.Unmarshal(meResp.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode me: %v", err)
	}
	if me["picture_url"] != picture {
		t.Fatalf("me picture_url=%v want %q", me["picture_url"], picture)
	}
}

func oidcLoginParams(t *testing.T, rec *httptest.ResponseRecorder) (string, string, string) {
	t.Helper()
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state"), u.Query().Get("nonce"), u.Query().Get("code_challenge")
}

func startOIDCLogin(t *testing.T, handler http.Handler) (state, nonce, verifier string, loginCookies []*http.Cookie) {
	t.Helper()

	loginReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login", nil)
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusFound {
		t.Fatalf("login status=%d", loginRec.Code)
	}

	state, nonce, verifier = oidcLoginParams(t, loginRec)
	if state == "" || nonce == "" || verifier == "" {
		t.Fatalf("missing oidc flow cookies")
	}
	return state, nonce, verifier, loginRec.Result().Cookies()
}

func completeOIDCCallback(t *testing.T, handler http.Handler, loginCookies []*http.Cookie, state string) *httptest.ResponseRecorder {
	t.Helper()

	callbackURL := "/api/v1/auth/oidc/callback?code=test-code&state=" + url.QueryEscape(state)
	callbackReq := httptest.NewRequest(http.MethodGet, callbackURL, nil)
	for _, c := range loginCookies {
		callbackReq.AddCookie(c)
	}

	callbackRec := httptest.NewRecorder()
	handler.ServeHTTP(callbackRec, callbackReq)
	return callbackRec
}

func TestOIDCExchangeRejectsMissingEmailVerified(t *testing.T) {
	idp := newMockOIDCProvider(t, "exchange-unverified-client")
	ctx := context.Background()

	client, err := appoidc.New(ctx, appoidc.Config{
		IssuerURL:    idp.issuer,
		ClientID:     idp.clientID,
		ClientSecret: "client-secret",
		RedirectURL:  "http://example.com/api/v1/auth/oidc/callback",
		Scopes:       []string{"openid", "profile", "email"},
	})
	if err != nil {
		t.Fatalf("oidc client: %v", err)
	}

	idp.pending["test-code"] = mockOIDCPending{
		nonce:             "test-nonce",
		sub:               "sub-1",
		email:             "unverified@example.com",
		name:              "Unverified User",
		omitEmailVerified: true,
	}

	claims, err := client.Exchange(ctx, "test-code", "test-verifier", "test-nonce")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	err = (appoidc.Policy{Issuer: idp.issuer, IdentityPolicy: "verified_email"}).Validate(claims)
	if err == nil {
		t.Fatal("expected policy to fail for missing email_verified")
	}
	if !errors.Is(err, appoidc.ErrEmailUnverified) {
		t.Fatalf("err=%v want ErrEmailUnverified", err)
	}
}

func TestOIDCExchangeRejectsFalseEmailVerified(t *testing.T) {
	idp := newMockOIDCProvider(t, "exchange-false-verified-client")
	ctx := context.Background()

	client, err := appoidc.New(ctx, appoidc.Config{
		IssuerURL:    idp.issuer,
		ClientID:     idp.clientID,
		ClientSecret: "client-secret",
		RedirectURL:  "http://example.com/api/v1/auth/oidc/callback",
		Scopes:       []string{"openid", "profile", "email"},
	})
	if err != nil {
		t.Fatalf("oidc client: %v", err)
	}

	falseVerified := false
	idp.pending["test-code"] = mockOIDCPending{
		nonce:         "test-nonce",
		sub:           "sub-1",
		email:         "unverified@example.com",
		name:          "Unverified User",
		emailVerified: &falseVerified,
	}

	claims, err := client.Exchange(ctx, "test-code", "test-verifier", "test-nonce")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	err = (appoidc.Policy{Issuer: idp.issuer, IdentityPolicy: "verified_email"}).Validate(claims)
	if err == nil {
		t.Fatal("expected policy to fail for email_verified=false")
	}
	if !errors.Is(err, appoidc.ErrEmailUnverified) {
		t.Fatalf("err=%v want ErrEmailUnverified", err)
	}
}

func TestOIDCCallbackRejectsUnverifiedEmail(t *testing.T) {
	idp := newMockOIDCProvider(t, "callback-unverified-client")
	redirectURL := "http://example.com/api/v1/auth/oidc/callback"
	handler, st := setupOIDCTestEnv(t, idp, redirectURL)

	email := fmt.Sprintf("oidc-unverified-%s@example.com", uuid.NewString())
	sub := "sub-" + uuid.NewString()

	state, nonce, _, loginCookies := startOIDCLogin(t, handler)

	falseVerified := false
	idp.pending["test-code"] = mockOIDCPending{
		nonce:         nonce,
		sub:           sub,
		email:         email,
		name:          "Unverified User",
		emailVerified: &falseVerified,
	}

	callbackRec := completeOIDCCallback(t, handler, loginCookies, state)
	if callbackRec.Code != http.StatusFound {
		t.Fatalf("callback status=%d body=%s", callbackRec.Code, callbackRec.Body.String())
	}
	if loc := callbackRec.Header().Get("Location"); loc != "/login?error=sso_failed" {
		t.Fatalf("unexpected redirect %q", loc)
	}

	user, err := st.GetUserByEmail(context.Background(), email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if user != nil {
		t.Fatalf("expected no user created for unverified email")
	}
}

func TestOIDCCallbackRejectsUnverifiedAdminEmail(t *testing.T) {
	databaseURL := config.TestDatabaseURL(t)
	idp := newMockOIDCProvider(t, "callback-admin-unverified-client")
	redirectURL := "http://example.com/api/v1/auth/oidc/callback"

	adminEmail := fmt.Sprintf("oidc-admin-unverified-%s@example.com", uuid.NewString())

	cfg := &config.Config{
		Addr:              ":8080",
		DatabaseURL:       databaseURL,
		SessionTTLHours:   24,
		CookieSecure:      false,
		LocalLoginEnabled: true,
		OIDC: config.OIDCConfig{
			Enabled:        true,
			AutoProvision:  true,
			IdentityPolicy: "verified_email",
			EmailAuthority: "provider_verified",
			IssuerURL:      idp.issuer,
			ClientID:       idp.clientID,
			ClientSecret:   "client-secret",
			RedirectURL:    redirectURL,
			Scopes:         []string{"openid", "profile", "email"},
			DefaultRole:    "viewer",
			ProviderName:   "Test SSO",
			AdminEmails:    []string{adminEmail},
		},
	}

	ctx := context.Background()
	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(st.Close)

	srv, err := api.New(ctx, cfg, st, testLogger())
	if err != nil {
		t.Fatalf("api server: %v", err)
	}
	handler := srv.Router(nil)

	sub := "sub-" + uuid.NewString()
	state, nonce, _, loginCookies := startOIDCLogin(t, handler)

	falseVerified := false
	idp.pending["test-code"] = mockOIDCPending{
		nonce:         nonce,
		sub:           sub,
		email:         adminEmail,
		name:          "Would-Be Admin",
		emailVerified: &falseVerified,
	}

	callbackRec := completeOIDCCallback(t, handler, loginCookies, state)
	if callbackRec.Code != http.StatusFound {
		t.Fatalf("callback status=%d body=%s", callbackRec.Code, callbackRec.Body.String())
	}
	if loc := callbackRec.Header().Get("Location"); loc != "/login?error=sso_failed" {
		t.Fatalf("unexpected redirect %q", loc)
	}

	user, err := st.GetUserByEmail(ctx, adminEmail)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if user != nil {
		t.Fatalf("expected no admin user minted for unverified email")
	}
}

func TestOIDCCallbackRejectsEmailCollision(t *testing.T) {
	idp := newMockOIDCProvider(t, "callback-link-client")
	redirectURL := "http://example.com/api/v1/auth/oidc/callback"
	handler, st := setupOIDCTestEnv(t, idp, redirectURL)
	ctx := context.Background()

	email := fmt.Sprintf("oidc-link-%s@example.com", uuid.NewString())
	sub := "sub-" + uuid.NewString()

	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	localUser, err := st.CreateUser(ctx, email, "Local User", &hash, store.RoleOperator, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatalf("create local user: %v", err)
	}

	state, nonce, _, loginCookies := startOIDCLogin(t, handler)
	idp.setPending("test-code", nonce, sub, email, "OIDC Linked User", "")

	callbackRec := completeOIDCCallback(t, handler, loginCookies, state)
	if callbackRec.Code != http.StatusFound {
		t.Fatalf("callback status=%d body=%s", callbackRec.Code, callbackRec.Body.String())
	}
	if loc := callbackRec.Header().Get("Location"); loc != "/login?error=sso_failed" {
		t.Fatalf("unexpected redirect %q", loc)
	}
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, idp.issuer, sub)
	if err != nil || identity != nil {
		t.Fatalf("unexpected linked identity: %v, %v", identity, err)
	}
	unchanged, err := st.GetUserByID(ctx, localUser.ID)
	if err != nil || unchanged == nil || unchanged.PasswordHash == nil || unchanged.Role != store.RoleOperator || unchanged.AuthProvider != store.AuthProviderLocal {
		t.Fatalf("local user changed: %+v, %v", unchanged, err)
	}
	if findCookie(callbackRec.Result().Cookies(), auth.SessionCookieName) != nil {
		t.Fatal("unexpected session")
	}
}

func TestEntraCallbackWithoutEmailOrVerification(t *testing.T) {
	ctx := context.Background()
	idp := newMockOIDCProvider(t, "entra-client")
	tenant := uuid.NewString()
	object := uuid.NewString()
	subject := uuid.NewString()
	cfg := &config.Config{DatabaseURL: config.TestDatabaseURL(t), SessionTTLHours: 24, LocalLoginEnabled: true, OIDC: config.OIDCConfig{Enabled: true, IssuerURL: idp.issuer, ClientID: idp.clientID, ClientSecret: "secret", RedirectURL: "http://example.com/api/v1/auth/oidc/callback", Scopes: []string{"openid", "profile", "email"}, DefaultRole: "viewer", ProviderType: "entra", TenantID: tenant, IdentityPolicy: "trusted_issuer", EmailAuthority: "none", AutoProvision: true, AdminObjectIDs: []string{object}}}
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
	state, nonce, _, cookies := startOIDCLogin(t, handler)
	idp.pending["test-code"] = mockOIDCPending{nonce: nonce, sub: subject, name: "Entra user", tenantID: tenant, objectID: object, omitEmail: true, omitEmailVerified: true}
	rec := completeOIDCCallback(t, handler, cookies, state)
	if rec.Header().Get("Location") != "/licenses" {
		t.Fatalf("callback failed: %s", rec.Header().Get("Location"))
	}
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, idp.issuer, subject)
	if err != nil || identity == nil {
		t.Fatalf("identity=%+v err=%v", identity, err)
	}
	user, err := st.GetUserByID(ctx, identity.UserID)
	if err != nil || user == nil || user.Email != "" || user.Role != store.RoleAdmin {
		t.Fatalf("user=%+v err=%v", user, err)
	}
	me := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, rec.Result().Cookies())
	if me.Code != http.StatusOK {
		t.Fatalf("me=%d %s", me.Code, me.Body.String())
	}
	var body map[string]any
	if err = json.Unmarshal(me.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["email"] != nil {
		t.Fatalf("email=%v", body["email"])
	}
}

func TestOIDCExchangeRejectsInvalidTokens(t *testing.T) {
	for _, tc := range []struct {
		name             string
		overrides        map[string]any
		invalidSignature bool
		nonce            string
	}{
		{"issuer", map[string]any{"iss": "https://wrong.example"}, false, "nonce"},
		{"audience", map[string]any{"aud": "other-client"}, false, "nonce"},
		{"expired", map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}, false, "nonce"},
		{"nonce", nil, false, "other-nonce"},
		{"signature", nil, true, "nonce"},
		{"null verification", map[string]any{"email_verified": nil}, false, "nonce"},
		{"malformed verification", map[string]any{"email_verified": "true"}, false, "nonce"},
		{"invalid authorized party", map[string]any{"azp": "other-client"}, false, "nonce"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			idp := newMockOIDCProvider(t, "client")
			client, err := appoidc.New(ctx, appoidc.Config{IssuerURL: idp.issuer, ClientID: idp.clientID, ClientSecret: "secret", RedirectURL: "http://example.com/callback", Scopes: []string{"openid"}})
			if err != nil {
				t.Fatal(err)
			}
			idp.pending["test-code"] = mockOIDCPending{nonce: "nonce", tokenOverrides: tc.overrides, invalidSignature: tc.invalidSignature}
			if _, err = client.Exchange(ctx, "test-code", "verifier", tc.nonce); err == nil {
				t.Fatal("invalid token accepted")
			}
		})
	}
}

func TestOIDCExchangeRefreshesRotatedSigningKey(t *testing.T) {
	ctx := context.Background()
	idp := newMockOIDCProvider(t, "rotation-client")
	client, err := appoidc.New(ctx, appoidc.Config{IssuerURL: idp.issuer, ClientID: idp.clientID, ClientSecret: "secret", RedirectURL: "http://example.com/callback", Scopes: []string{"openid"}})
	if err != nil {
		t.Fatal(err)
	}
	idp.pending["test-code"] = mockOIDCPending{nonce: "nonce", sub: "rotation-subject"}
	if _, err = client.Exchange(ctx, "test-code", "verifier", "nonce"); err != nil {
		t.Fatalf("initial signing key: %v", err)
	}
	idp.rotateKey(t)
	if _, err = client.Exchange(ctx, "test-code", "verifier", "nonce"); err != nil {
		t.Fatalf("rotated signing key: %v", err)
	}
}

func TestOIDCExchangeUsesPKCEVerifier(t *testing.T) {
	ctx := context.Background()
	idp := newMockOIDCProvider(t, "pkce-client")
	client, err := appoidc.New(ctx, appoidc.Config{IssuerURL: idp.issuer, ClientID: idp.clientID, ClientSecret: "secret", RedirectURL: "http://example.com/callback", Scopes: []string{"openid"}})
	if err != nil {
		t.Fatal(err)
	}
	verifier := strings.Repeat("a", 64)
	authorizationURL, err := url.Parse(client.AuthCodeURL("state", "nonce", verifier))
	if err != nil {
		t.Fatal(err)
	}
	if authorizationURL.Query().Get("code_challenge_method") != "S256" {
		t.Fatal("expected S256 PKCE")
	}
	idp.pending["test-code"] = mockOIDCPending{nonce: "nonce", challenge: authorizationURL.Query().Get("code_challenge")}
	if _, err = client.Exchange(ctx, "test-code", "wrong-verifier", "nonce"); err == nil {
		t.Fatal("wrong verifier accepted")
	}
	if _, err = client.Exchange(ctx, "test-code", verifier, "nonce"); err != nil {
		t.Fatalf("correct verifier rejected: %v", err)
	}
}

func TestNamedOIDCProvidersAndTransactions(t *testing.T) {
	ctx := context.Background()
	first := newMockOIDCProvider(t, "google-client")
	second := newMockOIDCProvider(t, "entra-client")
	first.expectedSecret = "secret-one"
	second.expectedSecret = "secret-two"
	subject := "shared-" + uuid.NewString()
	tenant := uuid.NewString()
	cfg := &config.Config{DatabaseURL: config.TestDatabaseURL(t), SessionTTLHours: 24, LocalLoginEnabled: true, OIDC: config.OIDCConfig{Enabled: true, Providers: []config.OIDCConfig{
		{ID: "first", Enabled: true, ProviderName: "First", ProviderType: "generic", IssuerURL: first.issuer, ClientID: first.clientID, ClientSecret: "secret-one", RedirectURL: "http://example.com/api/v1/auth/oidc/first/callback", Scopes: []string{"openid", "email"}, IdentityPolicy: "verified_email", EmailAuthority: "none", DefaultRole: "viewer", AutoProvision: true, AdminSubjects: []string{subject}},
		{ID: "second", Enabled: true, ProviderName: "Second", ProviderType: "entra", TenantID: tenant, IssuerURL: second.issuer, ClientID: second.clientID, ClientSecret: "secret-two", RedirectURL: "http://example.com/api/v1/auth/oidc/second/callback", Scopes: []string{"openid", "email"}, IdentityPolicy: "trusted_issuer", EmailAuthority: "none", DefaultRole: "viewer", AutoProvision: true},
		{ID: "disabled", Enabled: false},
	}}}
	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	one, err := api.New(ctx, cfg, st, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	two, err := api.New(ctx, cfg, st, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	handler1, handler2 := one.Router(nil), two.Router(nil)
	discovery := httptest.NewRecorder()
	handler1.ServeHTTP(discovery, httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers", nil))
	var listed struct {
		Providers []struct {
			ID string `json:"id"`
		} `json:"oidc_providers"`
	}
	if err = json.Unmarshal(discovery.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Providers) != 2 || listed.Providers[0].ID != "first" || listed.Providers[1].ID != "second" || strings.Contains(discovery.Body.String(), "secret-one") {
		t.Fatalf("discovery: %s", discovery.Body.String())
	}
	for _, path := range []string{"/api/v1/auth/oidc/login", "/api/v1/auth/oidc/disabled/login", "/api/v1/auth/oidc/unknown/login"} {
		rec := httptest.NewRecorder()
		handler1.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
	start := func(id string) (string, string, []*http.Cookie) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler1.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/"+id+"/login", nil))
		if rec.Code != http.StatusFound {
			t.Fatalf("start %s: %d", id, rec.Code)
		}
		state, nonce, _ := oidcLoginParams(t, rec)
		return state, nonce, rec.Result().Cookies()
	}
	callback := func(handler http.Handler, id, state string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/"+id+"/callback?code=test-code&state="+url.QueryEscape(state), nil)
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	stateA, nonceA, cookiesA := start("first")
	stateB, nonceB, cookiesB := start("second")
	first.setPending("test-code", nonceA, subject, "first-"+uuid.NewString()+"@example.com", "First", "")
	second.pending["test-code"] = mockOIDCPending{nonce: nonceB, sub: subject, name: "Second", tenantID: tenant, objectID: uuid.NewString(), omitEmail: true, omitEmailVerified: true}
	if loc := callback(handler2, "second", stateA, cookiesA).Header().Get("Location"); loc != "/login?error=sso_failed" {
		t.Fatalf("wrong provider: %s", loc)
	}
	if loc := callback(handler2, "first", stateA, nil).Header().Get("Location"); loc != "/login?error=sso_failed" {
		t.Fatalf("wrong browser: %s", loc)
	}
	// Both tab cookies are present in the same browser.
	browserCookies := append(append([]*http.Cookie(nil), cookiesA...), cookiesB...)
	firstCallback := callback(handler2, "first", stateA, browserCookies)
	if loc := firstCallback.Header().Get("Location"); loc != "/licenses" {
		t.Fatalf("first callback: %s", loc)
	}
	sessionCookie := findCookie(firstCallback.Result().Cookies(), auth.SessionCookieName)
	if sessionCookie == nil {
		t.Fatal("session cookie missing")
	}
	sum := sha256.Sum256([]byte(sessionCookie.Value))
	session, err := st.GetSessionByTokenHash(ctx, hex.EncodeToString(sum[:]))
	if err != nil || session == nil || session.OIDCProviderID == nil || *session.OIDCProviderID != "first" || session.UserIdentityID == nil {
		t.Fatalf("session identity missing: %+v %v", session, err)
	}
	if loc := callback(handler2, "first", stateA, cookiesA).Header().Get("Location"); loc != "/login?error=sso_failed" {
		t.Fatalf("replay: %s", loc)
	}
	if loc := callback(handler1, "second", stateB, browserCookies).Header().Get("Location"); loc != "/licenses" {
		t.Fatalf("second callback: %s", loc)
	}
	a, err := st.GetIdentityByIssuerAndSubject(ctx, first.issuer, subject)
	if err != nil || a == nil {
		t.Fatalf("first identity: %+v %v", a, err)
	}
	if *session.UserIdentityID != a.ID {
		t.Fatalf("session identity mismatch")
	}
	b, err := st.GetIdentityByIssuerAndSubject(ctx, second.issuer, subject)
	if err != nil || b == nil || b.UserID == a.UserID {
		t.Fatalf("second identity: %+v %v", b, err)
	}
	ua, err := st.GetUserByID(ctx, a.UserID)
	if err != nil || ua.Role != store.RoleAdmin {
		t.Fatalf("first role: %+v %v", ua, err)
	}
	ub, err := st.GetUserByID(ctx, b.UserID)
	if err != nil || ub.Role != store.RoleViewer {
		t.Fatalf("second role: %+v %v", ub, err)
	}
	// Renaming an alias does not change the issuer/subject identity.
	renamedCfg := *cfg
	renamedCfg.OIDC = cfg.OIDC
	renamedCfg.OIDC.Providers = append([]config.OIDCConfig(nil), cfg.OIDC.Providers...)
	renamedCfg.OIDC.Providers[0].ID = "renamed"
	renamedCfg.OIDC.Providers[0].RedirectURL = "http://example.com/api/v1/auth/oidc/renamed/callback"
	renamed, err := api.New(ctx, &renamedCfg, st, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	renamedHandler := renamed.Router(nil)
	startRec := httptest.NewRecorder()
	renamedHandler.ServeHTTP(startRec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/renamed/login", nil))
	state, nonce, _ := oidcLoginParams(t, startRec)
	first.setPending("test-code", nonce, subject, "different-"+uuid.NewString()+"@example.com", "Renamed", "")
	if loc := callback(renamedHandler, "renamed", state, startRec.Result().Cookies()).Header().Get("Location"); loc != "/licenses" {
		t.Fatalf("renamed callback: %s", loc)
	}
	after, err := st.GetIdentityByIssuerAndSubject(ctx, first.issuer, subject)
	if err != nil || after == nil || after.UserID != a.UserID {
		t.Fatalf("alias changed identity: %+v %v", after, err)
	}
}
