package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/logging"
	appoidc "github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const oidcFlowMaxAge = 10 * time.Minute
const oidcCookiePrefix = "openlicensd_oidc_"

type oidcProvider struct {
	config config.OIDCConfig
	client *appoidc.Client
}
type oidcFlowPayload struct {
	Nonce, Verifier, ReturnTo, Purpose, UserID, SessionID, Scope string
	DisplayName                                                  string
	PolicyFingerprint                                            string
	Identity                                                     *store.UserIdentity
	StartedAt                                                    time.Time
}

func identityPolicyFingerprint(cfg config.OIDCConfig) string {
	policy := struct {
		Type, IdentityPolicy, EmailAuthority, TenantID, AccessClaim string
		Allowed                                                     []string
	}{cfg.ProviderType, cfg.IdentityPolicy, cfg.EmailAuthority, cfg.TenantID, cfg.AccessPolicyClaim, cfg.AccessAllowedValues}
	encoded, _ := json.Marshal(policy) // Only strings and string slices are encoded.
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func (s *Server) providerForRequest(r *http.Request) *oidcProvider {
	id := chi.URLParam(r, "provider")
	if id == "" {
		id = "default"
	}
	return s.oidcProviders[id]
}
func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	p := s.providerForRequest(r)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	url, err := s.startOIDCFlow(w, r, p, oidcFlowPayload{Purpose: "login", ReturnTo: sanitizeReturnTo(r.URL.Query().Get("return_to"))})
	if err != nil {
		writeInternalError(w, r, err, "failed to start sso")
		return
	}
	http.Redirect(w, r, url, http.StatusFound)
}

func (s *Server) startOIDCFlow(w http.ResponseWriter, r *http.Request, p *oidcProvider, flow oidcFlowPayload) (string, error) {
	state, err := randomToken()
	if err != nil {
		return "", err
	}
	key, err := randomToken()
	if err != nil {
		return "", err
	}
	flow.Nonce, err = randomToken()
	if err != nil {
		return "", err
	}
	flow.Verifier, err = randomToken()
	if err != nil {
		return "", err
	}
	if flow.Purpose == "reauth" {
		flow.StartedAt = time.Now()
	}
	payload, err := encryptOIDCFlow(key, state, flow)
	if err != nil {
		return "", err
	}
	tx := store.OIDCTransaction{Purpose: flow.Purpose, BindingHash: oidcStateHash(key), ProviderID: p.config.ID, Issuer: p.config.IssuerURL, ClientID: p.config.ClientID, RedirectURL: p.config.RedirectURL, Payload: payload, ExpiresAt: time.Now().Add(oidcFlowMaxAge)}
	if err = s.store.CreateOIDCTransaction(r.Context(), oidcStateHash(state), tx); err != nil {
		return "", err
	}
	s.metrics.RecordOIDCStart(p.config.ID, flow.Purpose)
	setOIDCFlowCookie(w, oidcCookiePrefix+state, key, s.cfg.CookieSecure, int(oidcFlowMaxAge.Seconds()))
	if flow.Purpose == "reauth" {
		return p.client.ReauthenticationURL(state, flow.Nonce, flow.Verifier), nil
	}
	return p.client.AuthCodeURL(state, flow.Nonce, flow.Verifier), nil
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	p := s.providerForRequest(r)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	logger := logging.FromContext(r.Context()).With(slog.String("provider_id", p.config.ID))
	r = r.WithContext(logging.ContextWithLogger(r.Context(), logger.With(slog.String("operation", "callback"))))
	started := time.Now()
	outcome := "failure"
	defer func() { s.metrics.RecordOIDCCallback(p.config.ID, outcome, time.Since(started)) }()
	query := r.URL.Query()
	if len(query["state"]) != 1 || !validOIDCState(query.Get("state")) {
		redirectSSOError(w, r, "state_missing")
		return
	}
	state := query.Get("state")
	cookie, err := r.Cookie(oidcCookiePrefix + state)
	if err != nil || cookie.Value == "" {
		redirectSSOError(w, r, "browser_binding_missing")
		return
	}
	tx, err := s.store.ConsumeOIDCTransaction(r.Context(), oidcStateHash(state), oidcStateHash(cookie.Value), p.config.ID, p.config.IssuerURL, p.config.ClientID, p.config.RedirectURL)
	if err != nil {
		writeInternalError(w, r, err, "failed to complete sso")
		return
	}
	if tx == nil {
		redirectSSOError(w, r, "transaction_invalid")
		return
	}
	setOIDCFlowCookie(w, oidcCookiePrefix+state, "", s.cfg.CookieSecure, -1)
	payload, err := decryptOIDCFlow(cookie.Value, state, tx.Payload)
	if err != nil {
		redirectSSOError(w, r, "browser_binding_invalid")
		return
	}
	// Legacy transactions created before purpose was added are ordinary login flows.
	if payload.Purpose == "" {
		payload.Purpose = "login"
	}
	if payload.Purpose != tx.Purpose || (payload.Purpose != "login" && payload.Purpose != "link" && payload.Purpose != "reauth") {
		redirectSSOError(w, r, "transaction_invalid")
		return
	}
	r = r.WithContext(logging.ContextWithLogger(r.Context(), logger.With(slog.String("operation", payload.Purpose))))
	if len(query["iss"]) > 1 || (len(query["iss"]) == 1 && query.Get("iss") != p.config.IssuerURL) || len(query["error"]) > 1 || (len(query["error"]) > 0 && len(query["code"]) > 0) {
		redirectOIDCFlowError(w, r, payload.Purpose, "callback_invalid")
		return
	}
	if len(query["error"]) > 0 {
		redirectOIDCFlowError(w, r, payload.Purpose, "provider_error")
		return
	}
	if len(query["code"]) != 1 || query.Get("code") == "" {
		redirectOIDCFlowError(w, r, payload.Purpose, "code_missing")
		return
	}
	claims, err := p.client.Exchange(r.Context(), query.Get("code"), payload.Verifier, payload.Nonce)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "request timeout")
			return
		}
		reason := "exchange_failed"
		if errors.Is(err, appoidc.ErrTokenValidation) {
			reason = "token_validation_failed"
		}
		redirectOIDCFlowError(w, r, payload.Purpose, reason)
		return
	}
	policy := appoidc.Policy{Type: p.config.ProviderType, IdentityPolicy: p.config.IdentityPolicy, EmailAuthority: p.config.EmailAuthority, Issuer: p.config.IssuerURL, TenantID: p.config.TenantID}
	if err = policy.Validate(claims); err != nil {
		redirectOIDCFlowError(w, r, payload.Purpose, oidcPolicyReason(err))
		return
	}
	claims.ProviderID = p.config.ID
	if !auth.OIDCAccessAllowed(r.Context(), p.config, claims) {
		redirectOIDCFlowError(w, r, payload.Purpose, "access_denied")
		return
	}
	if payload.Purpose == "reauth" {
		userID, userErr := uuid.Parse(payload.UserID)
		sessionID, sessionErr := uuid.Parse(payload.SessionID)
		now := time.Now()
		if userErr != nil || sessionErr != nil || !store.ValidReauthenticationScope(payload.Scope) || payload.StartedAt.IsZero() || claims.AuthTime == nil || claims.AuthTime.After(now.Add(time.Minute)) || claims.AuthTime.Before(now.Add(-5*time.Minute)) || claims.AuthTime.Before(payload.StartedAt.Add(-time.Minute)) {
			redirectOIDCFlowError(w, r, "reauth", "fresh_authentication_required")
			return
		}
		identity, lookupErr := s.store.GetIdentityByIssuerAndSubject(r.Context(), claims.Issuer, claims.Subject)
		if lookupErr != nil || identity == nil || identity.State != store.IdentityActive || identity.UserID != userID {
			redirectOIDCFlowError(w, r, "reauth", "identity_mismatch")
			return
		}
		if err = s.store.GrantOIDCReauthentication(r.Context(), userID, sessionID, identity.ID, payload.Scope, *claims.AuthTime); err != nil {
			redirectOIDCFlowError(w, r, "reauth", "session_invalid")
			return
		}
		outcome = "reauth"
		target := sanitizeReturnTo(payload.ReturnTo)
		if target == "" {
			target = "/account"
		}
		parsed, _ := url.Parse(target)
		query := parsed.Query()
		query.Set("reauth", "success")
		parsed.RawQuery = query.Encode()
		http.Redirect(w, r, parsed.String(), http.StatusFound)
		return
	}
	if payload.Purpose == "link" {
		if s.completeOIDCLinkCallback(w, r, p, claims, payload) {
			outcome = "link"
		}
		return
	}
	resolved, err := auth.ResolveOIDCUser(r.Context(), s.store, p.config, policy, claims)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "request timeout")
			return
		}
		redirectSSOError(w, r, oidcResolutionReason(err))
		return
	}
	user, identity := resolved.User, resolved.Identity
	tokens, err := s.auth.CreateOIDCSessionForUser(r.Context(), user, p.config.ID, identity.ID, r.UserAgent(), s.clientIP.From(r))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "request timeout")
			return
		}
		redirectSSOError(w, r, "session_creation_failed")
		return
	}
	if err = s.store.ClearFailedLogin(r.Context(), user.ID); err != nil {
		logging.FromContext(r.Context()).Warn("clear failed login failed", slog.String("user_id", user.ID.String()), slog.Any("err", err))
	}
	s.auth.SetSessionCookies(w, tokens)
	outcome = "login"
	target := "/licenses"
	if v := sanitizeReturnTo(payload.ReturnTo); v != "" {
		target = v
	}
	http.Redirect(w, r, target, http.StatusFound)
}
func setOIDCFlowCookie(w http.ResponseWriter, name, value string, secure bool, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/api/v1/auth/oidc", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}
func validOIDCState(state string) bool {
	if len(state) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(state)
	return err == nil && hex.EncodeToString(decoded) == state
}
func oidcStateHash(state string) string {
	sum := sha256.Sum256([]byte(state))
	return hex.EncodeToString(sum[:])
}
func oidcAEAD(key string) (cipher.AEAD, error) {
	raw, err := hex.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return nil, fmt.Errorf("invalid binding")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func encryptOIDCFlow(key, state string, payload oidcFlowPayload) ([]byte, error) {
	aead, err := oidcAEAD(key)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, []byte(state)), nil
}
func decryptOIDCFlow(key, state string, data []byte) (oidcFlowPayload, error) {
	var payload oidcFlowPayload
	aead, err := oidcAEAD(key)
	if err != nil {
		return payload, err
	}
	if len(data) < aead.NonceSize() {
		return payload, fmt.Errorf("invalid transaction")
	}
	plain, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], []byte(state))
	if err != nil {
		return payload, err
	}
	err = json.Unmarshal(plain, &payload)
	return payload, err
}
func sanitizeReturnTo(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 2048 || value[0] != '/' || (len(value) > 1 && (value[1] == '/' || value[1] == '\\')) || strings.Contains(value, "://") {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host != "" || strings.HasPrefix(parsed.Path, "//") || strings.ContainsRune(parsed.Path, '\\') || strings.IndexFunc(parsed.Path, unicode.IsControl) >= 0 {
		return ""
	}
	return value
}
func oidcPolicyReason(err error) string {
	switch {
	case errors.Is(err, appoidc.ErrEmailMissing):
		return "email_missing"
	case errors.Is(err, appoidc.ErrEmailUnverified):
		return "email_unverified"
	case errors.Is(err, appoidc.ErrInvalidTenant):
		return "invalid_tenant"
	case errors.Is(err, appoidc.ErrInvalidObjectID):
		return "invalid_object_id"
	default:
		return "identity_policy_failed"
	}
}

func oidcResolutionReason(err error) string {
	switch {
	case errors.Is(err, auth.ErrAccountLinkRequired):
		return "account_link_required"
	case errors.Is(err, auth.ErrAutoProvisionDisabled):
		return "auto_provision_disabled"
	case errors.Is(err, auth.ErrUserDisabled):
		return "user_disabled"
	case errors.Is(err, auth.ErrIdentityRevoked):
		return "identity_revoked"
	case errors.Is(err, auth.ErrIdentityDetached):
		return "identity_detached"
	case errors.Is(err, store.ErrIdentityInactive):
		return "identity_inactive"
	case errors.Is(err, auth.ErrIdentityConflict), errors.Is(err, store.ErrConflict):
		return "identity_conflict"
	default:
		return "store_error"
	}
}

func redirectOIDCFlowError(w http.ResponseWriter, r *http.Request, purpose, reason string) {
	if purpose == "reauth" {
		logging.FromContext(r.Context()).Warn("oidc reauthentication failed", slog.String("reason", reason))
		http.Redirect(w, r, "/account?error=reauth_failed", http.StatusFound)
		return
	}
	if purpose == "link" {
		logging.FromContext(r.Context()).Warn("oidc link callback failed", slog.String("reason", reason))
		http.Redirect(w, r, "/account?error=link_failed", http.StatusFound)
		return
	}
	redirectSSOError(w, r, reason)
}
func redirectSSOError(w http.ResponseWriter, r *http.Request, reason string) {
	logging.FromContext(r.Context()).Warn("oidc callback failed", slog.String("reason", reason))
	http.Redirect(w, r, "/login?error=sso_failed", http.StatusFound)
}
func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
