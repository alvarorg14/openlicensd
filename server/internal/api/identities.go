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
	ID                       uuid.UUID `json:"id"`
	ProviderID               string    `json:"provider_id"`
	ProviderName             string    `json:"provider_name"`
	ProviderType             string    `json:"provider_type"`
	Issuer                   string    `json:"issuer"`
	Subject                  string    `json:"subject"`
	State                    string    `json:"state"`
	TenantID                 *string   `json:"tenant_id"`
	ObjectID                 *string   `json:"object_id"`
	Email                    *string   `json:"email"`
	EmailVerified            *bool     `json:"email_verified"`
	PreferredUsername        *string   `json:"preferred_username"`
	ConfiguredEmailAuthority *string   `json:"configured_email_authority"`
	CreatedAt                string    `json:"created_at"`
	LastLoginAt              *string   `json:"last_login_at"`
	Available                bool      `json:"available"`
}

func (s *Server) identitiesForUser(r *http.Request, id uuid.UUID) ([]identityResponse, error) {
	identities, err := s.store.ListUserIdentities(r.Context(), id)
	if err != nil {
		return nil, err
	}
	result := make([]identityResponse, 0, len(identities))
	for _, identity := range identities {
		row := identityResponse{ID: identity.ID, ProviderID: identity.ProviderID, ProviderName: identity.ProviderID, ProviderType: "generic", Issuer: identity.Issuer, Subject: identity.Subject, State: identity.State, TenantID: identity.TenantID, ObjectID: identity.ObjectID, Email: identity.Email, EmailVerified: identity.EmailVerified, PreferredUsername: identity.PreferredUsername, CreatedAt: formatRFC3339(identity.CreatedAt), LastLoginAt: formatRFC3339Ptr(identity.LastLoginAt)}
		for _, providerID := range s.oidcOrder {
			p := s.oidcProviders[providerID]
			if p.config.IssuerURL == identity.Issuer {
				row.ProviderID = providerID
				row.ProviderName = p.config.ProviderName
				row.ProviderType = p.config.ProviderType
				row.ConfiguredEmailAuthority = &p.config.EmailAuthority
				row.Available = identity.State == store.IdentityActive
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

func (s *Server) handleRelatedAccounts(w http.ResponseWriter, r *http.Request) {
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
	accounts, err := s.store.ListRelatedAccounts(r.Context(), id)
	if err != nil {
		writeInternalError(w, r, err, "failed to find related accounts")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}
func (s *Server) handleStartIdentityLink(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session authentication required")
		return
	}
	recent, err := s.store.RecentSession(r.Context(), principal.UserID, principal.SessionID, store.ReauthIdentityLink)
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
	recent, err := s.store.RecentSession(r.Context(), userID, sessionID, store.ReauthIdentityLink)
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
	payload, err := encryptOIDCFlow(key, state, oidcFlowPayload{Purpose: "link_confirm", UserID: flow.UserID, SessionID: flow.SessionID, Identity: identity, DisplayName: claims.Name, PolicyFingerprint: identityPolicyFingerprint(p.config)})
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
	if err != nil || flow.Purpose != "link_confirm" || flow.Identity == nil || flow.UserID != principal.UserID.String() || flow.SessionID != principal.SessionID.String() || flow.Identity.Issuer != p.config.IssuerURL || flow.Identity.ProviderID != p.config.ID || flow.PolicyFingerprint != identityPolicyFingerprint(p.config) {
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
	if !admin {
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

type pendingLinkRequest struct {
	State    string `json:"state"`
	Provider string `json:"provider"`
}

// loadPendingLink validates browser, provider, account and session binding without consuming the transaction.
func (s *Server) loadPendingLink(r *http.Request, principal *auth.Principal, req pendingLinkRequest) (*oidcProvider, *oidcFlowPayload, string, error) {
	provider := s.oidcProviders[req.Provider]
	if provider == nil || !validOIDCState(req.State) {
		return nil, nil, "", store.ErrConflict
	}
	cookie, err := r.Cookie(oidcLinkCookiePrefix + req.State)
	if err != nil || cookie.Value == "" {
		return nil, nil, "", store.ErrConflict
	}
	transaction, err := s.store.PeekOIDCLinkConfirmation(r.Context(), oidcStateHash(req.State), oidcStateHash(cookie.Value), provider.config.ID, provider.config.IssuerURL, provider.config.ClientID, provider.config.RedirectURL)
	if err != nil {
		return nil, nil, "", err
	}
	if transaction == nil {
		return nil, nil, "", store.ErrConflict
	}
	flow, err := decryptOIDCFlow(cookie.Value, req.State, transaction.Payload)
	if err != nil || flow.Purpose != "link_confirm" || flow.Identity == nil || flow.UserID != principal.UserID.String() || flow.SessionID != principal.SessionID.String() || flow.Identity.Issuer != provider.config.IssuerURL || flow.Identity.ProviderID != provider.config.ID || flow.PolicyFingerprint != identityPolicyFingerprint(provider.config) {
		return nil, nil, "", store.ErrConflict
	}
	return provider, &flow, cookie.Value, nil
}

func (s *Server) handlePreviewIdentityLink(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session authentication required")
		return
	}
	var req pendingLinkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRequestBodyError(w, r, err)
		return
	}
	provider, flow, _, err := s.loadPendingLink(r, principal, req)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusBadRequest, "invalid link confirmation")
		return
	}
	if err != nil {
		writeInternalError(w, r, err, "failed to inspect identity")
		return
	}
	recent, err := s.store.RecentSession(r.Context(), principal.UserID, principal.SessionID, store.ReauthIdentityLink)
	if err != nil {
		writeInternalError(w, r, err, "failed to check reauthentication")
		return
	}
	if !recent {
		writeError(w, http.StatusForbidden, "fresh authentication required")
		return
	}
	existing, err := s.store.GetIdentityByIssuerAndSubject(r.Context(), flow.Identity.Issuer, flow.Identity.Subject)
	if err != nil {
		writeInternalError(w, r, err, "failed to inspect identity")
		return
	}
	if existing != nil && (existing.State != store.IdentityDetached || existing.UserID != principal.UserID) {
		writeError(w, http.StatusConflict, "identity cannot be linked")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"provider_name": provider.config.ProviderName, "provider_type": provider.config.ProviderType, "name": flow.DisplayName, "email": flow.Identity.Email, "email_verified": flow.Identity.EmailVerified, "tenant_id": flow.Identity.TenantID})
}

func (s *Server) handleCancelIdentityLink(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session authentication required")
		return
	}
	var req pendingLinkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRequestBodyError(w, r, err)
		return
	}
	provider, _, key, err := s.loadPendingLink(r, principal, req)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusBadRequest, "invalid link confirmation")
		return
	}
	if err != nil {
		writeInternalError(w, r, err, "failed to cancel identity link")
		return
	}
	transaction, err := s.store.ConsumeOIDCLinkConfirmation(r.Context(), oidcStateHash(req.State), oidcStateHash(key), provider.config.ID, provider.config.IssuerURL, provider.config.ClientID, provider.config.RedirectURL)
	if err != nil {
		writeInternalError(w, r, err, "failed to cancel identity link")
		return
	}
	if transaction == nil {
		writeError(w, http.StatusBadRequest, "invalid link confirmation")
		return
	}
	setIdentityLinkCookie(w, oidcLinkCookiePrefix+req.State, "", s.cfg.CookieSecure, -1)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleIdentityReservations(w http.ResponseWriter, r *http.Request) {
	params, err := parseListParams(r, map[string]string{"created_at": "created_at"})
	if err != nil {
		if !writeListParamError(w, err) {
			writeError(w, http.StatusBadRequest, "invalid list parameters")
		}
		return
	}
	if params.Search != "" || params.Order != "desc" {
		writeError(w, http.StatusBadRequest, "search and ascending order are not supported")
		return
	}
	identities, total, err := s.store.ListIdentityReservations(r.Context(), params.Limit, params.Offset)
	if err != nil {
		writeInternalError(w, r, err, "failed to list identity reservations")
		return
	}
	type row struct {
		ID         uuid.UUID  `json:"id"`
		UserID     *uuid.UUID `json:"user_id"`
		ProviderID string     `json:"provider_id"`
		Issuer     string     `json:"issuer"`
		Subject    string     `json:"subject"`
		State      string     `json:"state"`
	}
	result := make([]row, 0, len(identities))
	for _, identity := range identities {
		var owner *uuid.UUID
		if identity.UserID != uuid.Nil {
			id := identity.UserID
			owner = &id
		}
		result = append(result, row{identity.ID, owner, identity.ProviderID, identity.Issuer, identity.Subject, identity.State})
	}
	writeJSON(w, http.StatusOK, newPageResponse(result, params.Page, params.PageSize, total))
}

func (s *Server) handleAdminIdentityTransition(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "administrator session required")
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "identity_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid identity id")
		return
	}
	action := chi.URLParam(r, "action")
	if action != "revoke" && action != "restore" && action != "release" {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if err = json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRequestBodyError(w, r, err)
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "explicit confirmation is required")
		return
	}
	err = s.store.AdminIdentityTransition(r.Context(), id, principal.UserID, principal.SessionID, action, s.authAvailability())
	switch {
	case errors.Is(err, store.ErrRecentAuthenticationRequired):
		writeError(w, http.StatusForbidden, "fresh administrator authentication required")
	case errors.Is(err, store.ErrLastAdmin):
		writeError(w, http.StatusConflict, "cannot remove the last usable administrator method")
	case errors.Is(err, store.ErrInvalidIdentityTransition):
		writeError(w, http.StatusConflict, "identity lifecycle transition is not allowed")
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, "identity not found")
	case err != nil:
		writeInternalError(w, r, err, "identity lifecycle operation failed")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleAdminRevokeUserSessions(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "administrator session required")
		return
	}
	target, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if err = json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRequestBodyError(w, r, err)
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "explicit confirmation is required")
		return
	}
	_, err = s.store.AdminRevokeUserSessions(r.Context(), target, principal.UserID, principal.SessionID)
	switch {
	case errors.Is(err, store.ErrRecentAuthenticationRequired):
		writeError(w, http.StatusForbidden, "fresh administrator authentication required")
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, "user not found")
	case err != nil:
		writeInternalError(w, r, err, "failed to revoke sessions")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
