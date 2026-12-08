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
)

const oidcFlowMaxAge = 10 * time.Minute
const oidcCookiePrefix = "openlicensd_oidc_"

type oidcProvider struct {
	config config.OIDCConfig
	client *appoidc.Client
}
type oidcFlowPayload struct{ Nonce, Verifier, ReturnTo string }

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
	state, err := randomToken()
	if err != nil {
		writeInternalError(w, r, err, "failed to start sso")
		return
	}
	key, err := randomToken()
	if err != nil {
		writeInternalError(w, r, err, "failed to start sso")
		return
	}
	nonce, err := randomToken()
	if err != nil {
		writeInternalError(w, r, err, "failed to start sso")
		return
	}
	verifier, err := randomToken()
	if err != nil {
		writeInternalError(w, r, err, "failed to start sso")
		return
	}
	payload, err := encryptOIDCFlow(key, state, oidcFlowPayload{Nonce: nonce, Verifier: verifier, ReturnTo: sanitizeReturnTo(r.URL.Query().Get("return_to"))})
	if err != nil {
		writeInternalError(w, r, err, "failed to start sso")
		return
	}
	_, err = s.store.DeleteExpiredOIDCTransactions(r.Context())
	if err != nil {
		writeInternalError(w, r, err, "failed to start sso")
		return
	}
	tx := store.OIDCTransaction{BindingHash: oidcStateHash(key), ProviderID: p.config.ID, Issuer: p.config.IssuerURL, ClientID: p.config.ClientID, RedirectURL: p.config.RedirectURL, Payload: payload, ExpiresAt: time.Now().Add(oidcFlowMaxAge)}
	if err = s.store.CreateOIDCTransaction(r.Context(), oidcStateHash(state), tx); err != nil {
		writeInternalError(w, r, err, "failed to start sso")
		return
	}
	setOIDCFlowCookie(w, oidcCookiePrefix+state, key, s.cfg.CookieSecure, int(oidcFlowMaxAge.Seconds()))
	http.Redirect(w, r, p.client.AuthCodeURL(state, nonce, verifier), http.StatusFound)
}
func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	p := s.providerForRequest(r)
	if p == nil {
		http.NotFound(w, r)
		return
	}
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
	if len(query["iss"]) > 1 || (len(query["iss"]) == 1 && query.Get("iss") != p.config.IssuerURL) || len(query["error"]) > 1 || (len(query["error"]) > 0 && len(query["code"]) > 0) {
		redirectSSOError(w, r, "callback_invalid")
		return
	}
	if len(query["error"]) > 0 {
		redirectSSOError(w, r, "provider_error")
		return
	}
	if len(query["code"]) != 1 || query.Get("code") == "" {
		redirectSSOError(w, r, "code_missing")
		return
	}
	claims, err := p.client.Exchange(r.Context(), query.Get("code"), payload.Verifier, payload.Nonce)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "request timeout")
			return
		}
		redirectSSOError(w, r, "exchange_failed")
		return
	}
	policy := appoidc.Policy{Type: p.config.ProviderType, IdentityPolicy: p.config.IdentityPolicy, EmailAuthority: p.config.EmailAuthority, Issuer: p.config.IssuerURL, TenantID: p.config.TenantID}
	if err = policy.Validate(claims); err != nil {
		if errors.Is(err, appoidc.ErrEmailUnverified) {
			redirectSSOError(w, r, "email_unverified")
		} else {
			redirectSSOError(w, r, "identity_policy_failed")
		}
		return
	}
	claims.ProviderID = p.config.ID
	user, err := auth.ResolveOIDCUser(r.Context(), s.store, p.config, policy, claims)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "request timeout")
			return
		}
		redirectSSOError(w, r, "user_resolution_failed")
		return
	}
	identity, err := s.store.GetIdentityByIssuerAndSubject(r.Context(), claims.Issuer, claims.Subject)
	if err != nil || identity == nil || identity.UserID != user.ID {
		redirectSSOError(w, r, "identity_missing")
		return
	}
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
