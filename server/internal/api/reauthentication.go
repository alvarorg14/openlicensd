package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/go-chi/chi/v5"
)

func (s *Server) handleLocalReauthentication(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession || !s.cfg.LocalLoginEnabled {
		writeError(w, http.StatusForbidden, "local session reauthentication unavailable")
		return
	}
	var req struct {
		Password string `json:"password"`
		Scope    string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRequestBodyError(w, r, err)
		return
	}
	if !store.ValidReauthenticationScope(req.Scope) || req.Password == "" {
		writeError(w, http.StatusBadRequest, "password and valid reauthentication scope are required")
		return
	}
	err := s.auth.ReauthenticateLocal(r.Context(), principal.UserID, principal.SessionID, req.Password, req.Scope)
	switch {
	case errors.Is(err, auth.ErrReauthenticationFailed), errors.Is(err, store.ErrRecentAuthenticationRequired):
		writeError(w, http.StatusForbidden, "reauthentication failed")
	case err != nil:
		writeInternalError(w, r, err, "reauthentication unavailable")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleReauthenticationStatus(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session reauthentication required")
		return
	}
	scope := r.URL.Query().Get("scope")
	if !store.ValidReauthenticationScope(scope) {
		writeError(w, http.StatusBadRequest, "valid reauthentication scope is required")
		return
	}
	recent, err := s.store.RecentSession(r.Context(), principal.UserID, principal.SessionID, scope)
	if err != nil {
		writeInternalError(w, r, err, "failed to check reauthentication")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]bool{"verified": recent})
}

func (s *Server) handleStartOIDCReauthentication(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok || principal.AuthMethod != auth.AuthMethodSession {
		writeError(w, http.StatusForbidden, "session reauthentication required")
		return
	}
	provider := s.oidcProviders[chi.URLParam(r, "provider")]
	if provider == nil {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Scope    string `json:"scope"`
		ReturnTo string `json:"return_to"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRequestBodyError(w, r, err)
		return
	}
	if !store.ValidReauthenticationScope(req.Scope) {
		writeError(w, http.StatusBadRequest, "valid reauthentication scope is required")
		return
	}
	identities, err := s.store.ListUserIdentities(r.Context(), principal.UserID)
	if err != nil {
		writeInternalError(w, r, err, "failed to check authentication methods")
		return
	}
	linked := false
	for _, identity := range identities {
		if identity.State == store.IdentityActive && identity.Issuer == provider.config.IssuerURL {
			linked = true
			break
		}
	}
	if !linked {
		writeError(w, http.StatusForbidden, "an active identity for this provider is required")
		return
	}
	target, err := s.startOIDCFlow(w, r, provider, oidcFlowPayload{Purpose: "reauth", UserID: principal.UserID.String(), SessionID: principal.SessionID.String(), Scope: req.Scope, ReturnTo: sanitizeReturnTo(req.ReturnTo)})
	if err != nil {
		writeInternalError(w, r, err, "failed to start reauthentication")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"authorization_url": target})
}
