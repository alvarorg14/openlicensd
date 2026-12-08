package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	appoidc "github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const oidcLinkCookiePrefix = "openlicensd_link_"

func (s *Server) authAvailability() store.AuthAvailability {
	availability := store.AuthAvailability{LocalEnabled: s.cfg.LocalLoginEnabled}
	for _, id := range s.oidcOrder {
		availability.Issuers = append(availability.Issuers, s.oidcProviders[id].config.IssuerURL)
	}
	return availability
}

type identityResponse struct {
	ID           uuid.UUID `json:"id"`
	ProviderID   string    `json:"provider_id"`
	ProviderName string    `json:"provider_name"`
	ProviderType string    `json:"provider_type"`
	Issuer       string    `json:"issuer"`
	Subject      string    `json:"subject"`
	TenantID     *string   `json:"tenant_id"`
	ObjectID     *string   `json:"object_id"`
	CreatedAt    string    `json:"created_at"`
	LastLoginAt  *string   `json:"last_login_at"`
	Available    bool      `json:"available"`
}

func (s *Server) identitiesForUser(r *http.Request, id uuid.UUID) ([]identityResponse, error) {
	identities, err := s.store.ListUserIdentities(r.Context(), id)
	if err != nil {
		return nil, err
	}
	result := make([]identityResponse, 0, len(identities))
	for _, identity := range identities {
		row := identityResponse{ID: identity.ID, ProviderID: identity.ProviderID, ProviderName: identity.ProviderID, ProviderType: "generic", Issuer: identity.Issuer, Subject: identity.Subject, TenantID: identity.TenantID, ObjectID: identity.ObjectID, CreatedAt: formatRFC3339(identity.CreatedAt), LastLoginAt: formatRFC3339Ptr(identity.LastLoginAt)}
		for _, providerID := range s.oidcOrder {
			p := s.oidcProviders[providerID]
			if p.config.IssuerURL == identity.Issuer {
				row.ProviderID = providerID
				row.ProviderName = p.config.ProviderName
				row.ProviderType = p.config.ProviderType
				row.Available = true
				break
			}
		}
		result = append(result, row)
	}
	return result, nil
}
func (s *Server) handleOwnIdentities(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session authentication required")
		return
	}
	result, err := s.identitiesForUser(r, principal.UserID)
	if err != nil {
		writeInternalError(w, r, err, "failed to list identities")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"identities": result})
}
func (s *Server) handleUserIdentities(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	user, err := s.store.GetUserByID(r.Context(), id)
	if err != nil {
		writeInternalError(w, r, err, "failed to load user")
		return
	}
	if user == nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	result, err := s.identitiesForUser(r, id)
	if err != nil {
		writeInternalError(w, r, err, "failed to list identities")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"identities": result})
}
func (s *Server) handleStartIdentityLink(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session authentication required")
		return
	}
	recent, err := s.store.RecentSession(r.Context(), principal.UserID, principal.SessionID)
	if err != nil {
		writeInternalError(w, r, err, "failed to check session")
		return
	}
	if !recent {
		writeError(w, http.StatusForbidden, "recent authentication required; sign in again")
		return
	}
	p := s.oidcProviders[chi.URLParam(r, "provider")]
	if p == nil {
		http.NotFound(w, r)
		return
	}
	target, err := s.startOIDCFlow(w, r, p, oidcFlowPayload{Purpose: "link", UserID: principal.UserID.String(), SessionID: principal.SessionID.String()})
	if err != nil {
		writeInternalError(w, r, err, "failed to start identity linking")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"authorization_url": target})
}
func (s *Server) completeOIDCLinkCallback(w http.ResponseWriter, r *http.Request, p *oidcProvider, claims *appoidc.Claims, flow oidcFlowPayload) bool {
	userID, err := uuid.Parse(flow.UserID)
	if err != nil {
		redirectOIDCFlowError(w, r, "link", "link_invalid")
		return false
	}
	sessionID, err := uuid.Parse(flow.SessionID)
	if err != nil {
		redirectOIDCFlowError(w, r, "link", "link_invalid")
		return false
	}
	recent, err := s.store.RecentSession(r.Context(), userID, sessionID)
	if err != nil || !recent {
		redirectOIDCFlowError(w, r, "link", "link_session_invalid")
		return false
	}
	state, err := randomToken()
	if err != nil {
		writeInternalError(w, r, err, "failed to complete identity linking")
		return false
	}
	key, err := randomToken()
	if err != nil {
		writeInternalError(w, r, err, "failed to complete identity linking")
		return false
	}
	identity := &store.UserIdentity{ProviderID: p.config.ID, Issuer: claims.Issuer, Subject: claims.Subject, Email: optionalIdentityString(claims.Email), EmailVerified: claims.EmailVerified, PreferredUsername: optionalIdentityString(claims.PreferredUsername), TenantID: optionalIdentityString(claims.TenantID), ObjectID: optionalIdentityString(claims.ObjectID)}
	payload, err := encryptOIDCFlow(key, state, oidcFlowPayload{Purpose: "link_confirm", UserID: flow.UserID, SessionID: flow.SessionID, Identity: identity})
	if err != nil {
		writeInternalError(w, r, err, "failed to complete identity linking")
		return false
	}
	tx := store.OIDCTransaction{Purpose: "link_confirm", BindingHash: oidcStateHash(key), ProviderID: p.config.ID, Issuer: p.config.IssuerURL, ClientID: p.config.ClientID, RedirectURL: p.config.RedirectURL, Payload: payload, ExpiresAt: time.Now().Add(oidcFlowMaxAge)}
	if err = s.store.CreateOIDCTransaction(r.Context(), oidcStateHash(state), tx); err != nil {
		writeInternalError(w, r, err, "failed to complete identity linking")
		return false
	}
	setIdentityLinkCookie(w, oidcLinkCookiePrefix+state, key, s.cfg.CookieSecure, int(oidcFlowMaxAge.Seconds()))
	http.Redirect(w, r, "/account#oidc_link="+state+"&provider="+url.QueryEscape(p.config.ID), http.StatusFound)
	return true
}
func setIdentityLinkCookie(w http.ResponseWriter, name, value string, secure bool, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/api/v1/auth/identities", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}
func optionalIdentityString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Server) handleConfirmIdentityLink(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session authentication required")
		return
	}
	var req struct {
		State    string `json:"state"`
		Provider string `json:"provider"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRequestBodyError(w, r, err)
		return
	}
	p := s.oidcProviders[req.Provider]
	if p == nil || !validOIDCState(req.State) {
		writeError(w, http.StatusBadRequest, "invalid link confirmation")
		return
	}
	cookie, err := r.Cookie(oidcLinkCookiePrefix + req.State)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid link confirmation")
		return
	}
	tx, err := s.store.ConsumeOIDCLinkConfirmation(r.Context(), oidcStateHash(req.State), oidcStateHash(cookie.Value), p.config.ID, p.config.IssuerURL, p.config.ClientID, p.config.RedirectURL)
	if err != nil {
		writeInternalError(w, r, err, "failed to confirm identity")
		return
	}
	if tx == nil || tx.Purpose != "link_confirm" {
		writeError(w, http.StatusBadRequest, "invalid link confirmation")
		return
	}
	setIdentityLinkCookie(w, oidcLinkCookiePrefix+req.State, "", s.cfg.CookieSecure, -1)
	flow, err := decryptOIDCFlow(cookie.Value, req.State, tx.Payload)
	if err != nil || flow.Purpose != "link_confirm" || flow.Identity == nil || flow.UserID != principal.UserID.String() || flow.SessionID != principal.SessionID.String() || flow.Identity.Issuer != p.config.IssuerURL || flow.Identity.ProviderID != p.config.ID {
		writeError(w, http.StatusBadRequest, "invalid link confirmation")
		return
	}
	identity, err := s.store.LinkVerifiedIdentity(r.Context(), principal.UserID, principal.SessionID, *flow.Identity)
	if errors.Is(err, store.ErrRecentAuthenticationRequired) {
		writeError(w, http.StatusForbidden, "recent authentication required; sign in again")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "identity cannot be linked")
		return
	}
	if err != nil {
		writeInternalError(w, r, err, "failed to link identity")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": identity.ID.String()})
}
func (s *Server) handleUnlinkIdentity(w http.ResponseWriter, r *http.Request) {
	s.unlinkIdentity(w, r, false)
}
func (s *Server) handleAdminUnlinkIdentity(w http.ResponseWriter, r *http.Request) {
	s.unlinkIdentity(w, r, true)
}
func (s *Server) unlinkIdentity(w http.ResponseWriter, r *http.Request, admin bool) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session authentication required")
		return
	}
	target := principal.UserID
	var err error
	if admin {
		target, err = uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid user id")
			return
		}
	}
	identityID, err := uuid.Parse(chi.URLParam(r, "identity_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid identity id")
		return
	}
	actor, err := s.store.GetUserByID(r.Context(), principal.UserID)
	if err != nil || actor == nil {
		writeError(w, http.StatusUnauthorized, "invalid session")
		return
	}
	issuers := make([]string, 0, len(s.oidcOrder))
	for _, id := range s.oidcOrder {
		issuers = append(issuers, s.oidcProviders[id].config.IssuerURL)
	}
	var sessionID *uuid.UUID
	if !admin || target == principal.UserID {
		sessionID = &principal.SessionID
	}
	err = s.store.UnlinkIdentity(r.Context(), target, identityID, issuers, s.cfg.LocalLoginEnabled, actor, principal.SessionID, sessionID)
	switch {
	case errors.Is(err, store.ErrRecentAuthenticationRequired):
		writeError(w, http.StatusForbidden, "recent authentication required; sign in again")
	case errors.Is(err, store.ErrLastAuthenticationMethod):
		writeError(w, http.StatusConflict, "cannot remove the last usable authentication method")
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, "identity not found")
	case err != nil:
		writeInternalError(w, r, err, "failed to unlink identity")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleAdminProvisionIdentity(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session authentication required")
		return
	}
	target, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var req struct {
		Provider string `json:"provider"`
		Subject  string `json:"subject"`
		Confirm  bool   `json:"confirm"`
	}
	if err = json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRequestBodyError(w, r, err)
		return
	}
	provider := s.oidcProviders[req.Provider]
	if provider == nil || !req.Confirm || req.Subject == "" || len(req.Subject) > 255 || strings.TrimSpace(req.Subject) != req.Subject {
		writeError(w, http.StatusBadRequest, "provider, confirmed immutable subject, and explicit confirmation are required")
		return
	}
	identity, err := s.store.AdminProvisionIdentity(r.Context(), target, principal.UserID, principal.SessionID, store.UserIdentity{ProviderID: provider.config.ID, Issuer: provider.config.IssuerURL, Subject: req.Subject})
	switch {
	case errors.Is(err, store.ErrRecentAuthenticationRequired):
		writeError(w, http.StatusForbidden, "recent administrator authentication required")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "identity cannot be linked")
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, "user not found")
	case err != nil:
		writeInternalError(w, r, err, "failed to provision identity")
	default:
		writeJSON(w, http.StatusCreated, map[string]string{"id": identity.ID.String()})
	}
}
