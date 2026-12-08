package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

const (
	SessionCookieName = "openlicensd_session"
	CSRFCookieName    = "openlicensd_csrf"
	CSRFHeaderName    = "X-CSRF-Token"

	maxFailedAttempts = 5
	lockoutDuration   = 15 * time.Minute
	sessionTouchMin   = 5 * time.Minute
	apiTokenPrefix    = "olsd_"

	// bcrypt hash of "dummy-password-for-timing" — used when user not found.
	dummyPasswordHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
)

var (
	errInvalidSession  = errors.New("invalid session")
	errInvalidAPIToken = errors.New("invalid api token")
)

type AuthMethod string

const (
	AuthMethodSession  AuthMethod = "session"
	AuthMethodAPIToken AuthMethod = "api_token"
)

type contextKey string

const principalContextKey contextKey = "principal"

type Principal struct {
	UserID       uuid.UUID
	Email        string
	Name         string
	Role         store.Role
	AuthProvider string
	PictureURL   *string
	SessionID    uuid.UUID
	HasPassword  bool
	AuthMethod   AuthMethod
	TokenID      uuid.UUID
	TokenPrefix  string
}

func (p *Principal) ActingUserID() *uuid.UUID {
	if p == nil || p.AuthMethod == AuthMethodAPIToken || p.UserID == uuid.Nil {
		return nil
	}
	id := p.UserID
	return &id
}

type Service struct {
	store              *store.Store
	sessionTTL         time.Duration
	sessionMaxLifetime time.Duration
	cookieSecure       bool
	logger             *slog.Logger
	checkOIDCIssuers   bool
	enabledOIDCIssuers map[string]bool
}

// SetEnabledOIDCIssuers enforces the optional provider-disable policy for each
// request. Issuers are immutable identity keys; aliases can change safely.
func (s *Service) SetEnabledOIDCIssuers(issuers []string) {
	s.checkOIDCIssuers = true
	s.enabledOIDCIssuers = make(map[string]bool, len(issuers))
	for _, issuer := range issuers {
		s.enabledOIDCIssuers[issuer] = true
	}
}

var ErrReauthenticationFailed = errors.New("reauthentication failed")

// ReauthenticateLocal verifies a fresh password and binds one scoped proof to
// the current user and session; no application session is created.
func (s *Service) ReauthenticateLocal(ctx context.Context, userID, sessionID uuid.UUID, password, scope string) error {
	if !store.ValidReauthenticationScope(scope) {
		return ErrReauthenticationFailed
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user == nil || user.DisabledAt != nil || user.PasswordHash == nil || (user.LockedUntil != nil && user.LockedUntil.After(time.Now())) {
		return ErrReauthenticationFailed
	}
	if bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte(password)) != nil {
		if err := s.store.RecordFailedLogin(ctx, userID, maxFailedAttempts, lockoutDuration); err != nil {
			return err
		}
		return ErrReauthenticationFailed
	}
	return s.store.GrantLocalReauthentication(ctx, userID, sessionID, scope, *user.PasswordHash)
}

func NewService(st *store.Store, sessionTTL time.Duration, cookieSecure bool, logger *slog.Logger, maxLifetime ...time.Duration) *Service {
	maximum := 168 * time.Hour
	if len(maxLifetime) > 0 && maxLifetime[0] > 0 {
		maximum = maxLifetime[0]
	}
	return &Service{
		store:              st,
		sessionTTL:         sessionTTL,
		sessionMaxLifetime: maximum,
		cookieSecure:       cookieSecure,
		logger:             logger,
	}
}

func (s *Service) Login(ctx context.Context, email, password, userAgent, clientIP string) (*store.User, *SessionTokens, error) {
	user, err := s.store.GetUserByEmail(ctx, email)
	if err != nil {
		return nil, nil, err
	}

	hashToCompare := dummyPasswordHash
	if user != nil && user.PasswordHash != nil {
		hashToCompare = *user.PasswordHash
	}

	if user != nil && user.PasswordHash == nil {
		s.logLoginFailure(email, clientIP, "no_password_set")
		return nil, nil, errors.New("invalid credentials")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(hashToCompare), []byte(password)); err != nil {
		if user != nil {
			if recordErr := s.store.RecordFailedLogin(ctx, user.ID, maxFailedAttempts, lockoutDuration); recordErr != nil {
				s.logger.Warn("record failed login failed",
					slog.String("user_id", user.ID.String()),
					slog.Any("err", recordErr),
				)
			} else if updated, fetchErr := s.store.GetUserByID(ctx, user.ID); fetchErr == nil && updated != nil &&
				updated.LockedUntil != nil && updated.LockedUntil.After(time.Now()) &&
				updated.FailedLoginAttempts >= maxFailedAttempts {
				s.logger.Warn("account locked",
					slog.String("email", email),
					slog.String("client_ip", clientIP),
					slog.String("user_id", user.ID.String()),
				)
			}
		}
		s.logLoginFailure(email, clientIP, "bad_password")
		return nil, nil, errors.New("invalid credentials")
	}

	if user == nil {
		s.logLoginFailure(email, clientIP, "unknown_user")
		return nil, nil, errors.New("invalid credentials")
	}

	if user.DisabledAt != nil {
		s.logLoginFailure(email, clientIP, "user_disabled")
		return nil, nil, errors.New("invalid credentials")
	}

	if user.LockedUntil != nil && user.LockedUntil.After(time.Now()) {
		s.logLoginFailure(email, clientIP, "account_locked")
		return nil, nil, errors.New("invalid credentials")
	}

	if err := s.store.ClearFailedLogin(ctx, user.ID); err != nil {
		return nil, nil, err
	}

	tokens, err := s.createSession(ctx, user, store.AuthProviderLocal, userAgent, clientIP)
	if err != nil {
		return nil, nil, err
	}

	s.logger.Info("login succeeded",
		slog.String("user_id", user.ID.String()),
		slog.String("email", email),
		slog.String("auth_provider", store.AuthProviderLocal),
		slog.String("client_ip", clientIP),
	)

	return user, tokens, nil
}

func (s *Service) logLoginFailure(email, clientIP, reason string) {
	s.logger.Warn("login failed",
		slog.String("email", email),
		slog.String("client_ip", clientIP),
		slog.String("reason", reason),
	)
}

// CreateSessionForUser creates a session for an already-authenticated user (e.g. OIDC in Phase 2).
func (s *Service) CreateSessionForUser(ctx context.Context, user *store.User, authProvider, userAgent, clientIP string) (*SessionTokens, error) {
	if user.DisabledAt != nil {
		return nil, errors.New("user is disabled")
	}
	return s.createSession(ctx, user, authProvider, userAgent, clientIP)
}

func (s *Service) CreateOIDCSessionForUser(ctx context.Context, user *store.User, providerID string, identityID uuid.UUID, userAgent, clientIP string) (*SessionTokens, error) {
	if user.DisabledAt != nil {
		return nil, errors.New("user is disabled")
	}
	return s.createSessionWithIdentity(ctx, user, store.AuthProviderOIDC, userAgent, clientIP, &providerID, &identityID)
}

type SessionTokens struct {
	SessionToken string
	CSRFToken    string
	SessionID    uuid.UUID
	MaxAge       int
}

func (s *Service) createSession(ctx context.Context, user *store.User, authProvider, userAgent, clientIP string) (*SessionTokens, error) {
	return s.createSessionWithIdentity(ctx, user, authProvider, userAgent, clientIP, nil, nil)
}
func (s *Service) createSessionWithIdentity(ctx context.Context, user *store.User, authProvider, userAgent, clientIP string, providerID *string, identityID *uuid.UUID) (*SessionTokens, error) {
	sessionToken, err := generateToken()
	if err != nil {
		return nil, err
	}
	csrfToken, err := generateToken()
	if err != nil {
		return nil, err
	}

	tokenHash := hashToken(sessionToken)
	expiresAt := time.Now().Add(s.sessionTTL)

	var ua, ip *string
	if userAgent != "" {
		ua = &userAgent
	}
	if clientIP != "" {
		ip = &clientIP
	}

	var sess *store.Session
	if providerID != nil && identityID != nil {
		sess, err = s.store.CreateOIDCSession(ctx, user.ID, tokenHash, *providerID, *identityID, ua, ip, expiresAt, s.sessionMaxLifetime)
	} else {
		sess, err = s.store.CreateSession(ctx, user.ID, tokenHash, authProvider, ua, ip, expiresAt, s.sessionMaxLifetime)
	}
	if err != nil {
		return nil, err
	}

	return &SessionTokens{
		SessionToken: sessionToken,
		CSRFToken:    csrfToken,
		SessionID:    sess.ID,
		MaxAge:       cookieMaxAge(time.Until(sess.ExpiresAt)),
	}, nil
}

func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, err := s.authenticateRequest(w, r)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				writeGatewayTimeout(w)
				return
			}
			message := "invalid session"
			if errors.Is(err, errInvalidAPIToken) {
				message = "invalid api token"
			}
			writeAuthError(w, message)
			return
		}

		ctx := context.WithValue(r.Context(), principalContextKey, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Service) authenticateRequest(w http.ResponseWriter, r *http.Request) (*Principal, error) {
	if token, ok := bearerTokenFromHeader(r.Header.Get("Authorization")); ok {
		return s.authenticateAPIToken(r, token)
	}
	return s.authenticateSession(w, r)
}

func (s *Service) authenticateAPIToken(r *http.Request, rawToken string) (*Principal, error) {
	tokenHash := hashToken(rawToken)
	tok, err := s.store.GetAPITokenByHash(r.Context(), tokenHash)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, errInvalidAPIToken
	}
	if tok == nil {
		return nil, errInvalidAPIToken
	}

	if tok.LastUsedAt == nil || time.Since(*tok.LastUsedAt) >= sessionTouchMin {
		if touchErr := s.store.TouchAPIToken(r.Context(), tok.ID); touchErr != nil {
			s.logger.Warn("touch api token failed",
				slog.String("token_id", tok.ID.String()),
				slog.Any("err", touchErr),
			)
		}
	}

	return &Principal{
		Name:        tok.Name,
		Role:        tok.Role,
		AuthMethod:  AuthMethodAPIToken,
		TokenID:     tok.ID,
		TokenPrefix: tok.TokenPrefix,
	}, nil
}

func (s *Service) authenticateSession(w http.ResponseWriter, r *http.Request) (*Principal, error) {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil, errInvalidSession
	}

	tokenHash := hashToken(cookie.Value)
	sess, err := s.store.GetSessionByTokenHash(r.Context(), tokenHash)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, errInvalidSession
	}
	if sess == nil {
		return nil, errInvalidSession
	}

	user, err := s.store.GetUserByID(r.Context(), sess.UserID)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, errInvalidSession
	}
	if user == nil || user.DisabledAt != nil {
		return nil, errInvalidSession
	}
	if s.checkOIDCIssuers && sess.AuthProvider == store.AuthProviderOIDC {
		if sess.UserIdentityID == nil {
			_ = s.store.RevokeSession(r.Context(), sess.ID)
			return nil, errInvalidSession
		}
		identity, lookupErr := s.store.GetIdentityByID(r.Context(), *sess.UserIdentityID)
		if lookupErr != nil {
			return nil, lookupErr
		}
		if identity == nil || identity.State != store.IdentityActive || identity.UserID != user.ID || !s.enabledOIDCIssuers[identity.Issuer] {
			_ = s.store.RevokeSession(r.Context(), sess.ID)
			return nil, errInvalidSession
		}
	}

	if isUnsafeMethod(r.Method) {
		csrfCookie, err := r.Cookie(CSRFCookieName)
		if err != nil || csrfCookie.Value == "" {
			return nil, errInvalidSession
		}
		csrfHeader := r.Header.Get(CSRFHeaderName)
		if csrfHeader == "" || subtle.ConstantTimeCompare([]byte(csrfCookie.Value), []byte(csrfHeader)) != 1 {
			return nil, errInvalidSession
		}
	}

	if time.Since(sess.LastSeenAt) >= sessionTouchMin {
		newExpiry := time.Now().Add(s.sessionTTL)
		if touchErr := s.store.TouchSession(r.Context(), sess.ID, newExpiry); touchErr != nil {
			if errors.Is(touchErr, pgx.ErrNoRows) {
				return nil, errInvalidSession
			}
			s.logger.Warn("touch session failed",
				slog.String("session_id", sess.ID.String()),
				slog.Any("err", touchErr),
			)
		} else {
			if newExpiry.After(sess.AbsoluteExpiresAt) {
				newExpiry = sess.AbsoluteExpiresAt
			}
			csrf := ""
			if c, err := r.Cookie(CSRFCookieName); err == nil {
				csrf = c.Value
			}
			s.setSessionCookies(w, cookie.Value, csrf, cookieMaxAge(time.Until(newExpiry)))
		}
	}

	return &Principal{
		UserID:       user.ID,
		Email:        user.Email,
		Name:         user.Name,
		Role:         user.Role,
		AuthProvider: sess.AuthProvider,
		PictureURL:   user.PictureURL,
		SessionID:    sess.ID,
		HasPassword:  user.PasswordHash != nil,
		AuthMethod:   AuthMethodSession,
	}, nil
}

func RequireRole(roles ...store.Role) func(http.Handler) http.Handler {
	allowed := make(map[store.Role]struct{}, len(roles))
	for _, role := range roles {
		allowed[role] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := PrincipalFromContext(r.Context())
			if !ok {
				writeAuthError(w, "unauthorized")
				return
			}

			if _, ok := allowed[principal.Role]; !ok {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"forbidden"}`))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func (s *Service) Logout(ctx context.Context, sessionID uuid.UUID) error {
	return s.store.RevokeSession(ctx, sessionID)
}

func (s *Service) SetSessionCookies(w http.ResponseWriter, tokens *SessionTokens) {
	maxAge := tokens.MaxAge
	if maxAge <= 0 {
		maxAge = cookieMaxAge(min(s.sessionTTL, s.sessionMaxLifetime))
	}
	s.setSessionCookies(w, tokens.SessionToken, tokens.CSRFToken, maxAge)
}

func cookieMaxAge(duration time.Duration) int {
	seconds := int(duration.Seconds())
	if seconds < 1 {
		return 1
	}
	return seconds
}

func (s *Service) setSessionCookies(w http.ResponseWriter, sessionToken, csrfToken string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sessionToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAge,
	})
	if csrfToken == "" {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    csrfToken,
		Path:     "/",
		HttpOnly: false,
		Secure:   s.cookieSecure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAge,
	})
}

func (s *Service) ClearSessionCookies(w http.ResponseWriter) {
	clearCookie := func(name string, httpOnly bool) {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			HttpOnly: httpOnly,
			Secure:   s.cookieSecure,
			SameSite: http.SameSiteStrictMode,
			MaxAge:   -1,
		})
	}
	clearCookie(SessionCookieName, true)
	clearCookie(CSRFCookieName, false)
}

func PrincipalFromContext(ctx context.Context) (*Principal, bool) {
	principal, ok := ctx.Value(principalContextKey).(*Principal)
	return principal, ok
}

func writeAuthError(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"` + message + `"}`))
}

func writeGatewayTimeout(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusGatewayTimeout)
	_, _ = w.Write([]byte(`{"error":"request timeout"}`))
}

func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func VerifyPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// GenerateAPIToken returns a raw bearer token, its SHA-256 hash, and a display prefix.
func GenerateAPIToken() (raw, hash, prefix string, err error) {
	tokenHex, err := generateToken()
	if err != nil {
		return "", "", "", err
	}
	raw = apiTokenPrefix + tokenHex
	hash = hashToken(raw)
	prefix = apiTokenPrefix + tokenHex[:8]
	return raw, hash, prefix, nil
}

func bearerTokenFromHeader(header string) (string, bool) {
	if header == "" {
		return "", false
	}
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

func isUnsafeMethod(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}
