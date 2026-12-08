package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Session struct {
	ID                uuid.UUID
	UserID            uuid.UUID
	TokenHash         string
	AuthProvider      string
	OIDCProviderID    *string
	UserIdentityID    *uuid.UUID
	UserAgent         *string
	ClientIP          *string
	CreatedAt         time.Time
	LastSeenAt        time.Time
	ExpiresAt         time.Time
	AbsoluteExpiresAt time.Time
	RevokedAt         *time.Time
}

const sessionColumns = `
	id, user_id, token_hash, auth_provider, oidc_provider_id, user_identity_id, user_agent, client_ip,
	created_at, last_seen_at, expires_at, absolute_expires_at, revoked_at
`

func maxLifetimeSeconds(lifetimes []time.Duration) int64 {
	if len(lifetimes) == 0 || lifetimes[0] <= 0 {
		return int64((168 * time.Hour).Seconds())
	}
	return int64(lifetimes[0].Seconds())
}

func (s *Store) CreateSession(ctx context.Context, userID uuid.UUID, tokenHash, authProvider string, userAgent, clientIP *string, expiresAt time.Time, lifetime ...time.Duration) (*Session, error) {
	if authProvider == "" {
		authProvider = AuthProviderLocal
	}
	if authProvider != AuthProviderLocal {
		return nil, errors.New("OIDC sessions require an authenticated identity")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return nil, err
	}
	var enabled bool
	if err = tx.QueryRow(ctx, `SELECT disabled_at IS NULL FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&enabled); err != nil {
		return nil, err
	}
	if !enabled {
		return nil, errors.New("user is disabled")
	}
	session, err := scanSession(tx.QueryRow(ctx, `INSERT INTO sessions (user_id,token_hash,auth_provider,user_agent,client_ip,expires_at,absolute_expires_at) VALUES ($1,$2,$3,$4,$5,LEAST($6,NOW()+($7 * INTERVAL '1 second')),NOW()+($7 * INTERVAL '1 second')) RETURNING `+sessionColumns, userID, tokenHash, authProvider, userAgent, clientIP, expiresAt, maxLifetimeSeconds(lifetime)))
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return session, nil
}

// CreateOIDCSession records the provider and authenticated identity when they belong to the user.
func (s *Store) CreateOIDCSession(ctx context.Context, userID uuid.UUID, tokenHash, providerID string, identityID uuid.UUID, userAgent, clientIP *string, expiresAt time.Time, lifetime ...time.Duration) (*Session, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return nil, err
	}
	var enabled bool
	if err = tx.QueryRow(ctx, `SELECT disabled_at IS NULL FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&enabled); err != nil {
		return nil, err
	}
	if !enabled {
		return nil, errors.New("user is disabled")
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT state='active' FROM user_identities WHERE id=$1 AND user_id=$2 FOR UPDATE`, identityID, userID).Scan(&active); err != nil {
		return nil, err
	}
	if !active {
		return nil, ErrIdentityInactive
	}
	session, err := scanSession(tx.QueryRow(ctx, `INSERT INTO sessions (user_id,token_hash,auth_provider,oidc_provider_id,user_identity_id,user_agent,client_ip,expires_at,absolute_expires_at) VALUES ($1,$2,'oidc',$3,$4,$5,$6,LEAST($7,NOW()+($8 * INTERVAL '1 second')),NOW()+($8 * INTERVAL '1 second')) RETURNING `+sessionColumns, userID, tokenHash, providerID, identityID, userAgent, clientIP, expiresAt, maxLifetimeSeconds(lifetime)))
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return session, nil
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*Session, error) {
	const q = `
		SELECT ` + sessionColumns + `
		FROM sessions
		WHERE token_hash = $1
		  AND revoked_at IS NULL
		  AND expires_at > NOW()
		  AND absolute_expires_at > NOW()
	`

	row := s.pool.QueryRow(ctx, q, tokenHash)
	sess, err := scanSession(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return sess, nil
}

func (s *Store) TouchSession(ctx context.Context, id uuid.UUID, expiresAt time.Time) error {
	const q = `
		UPDATE sessions
		SET last_seen_at = NOW(), expires_at = LEAST($2, absolute_expires_at)
		WHERE id = $1 AND revoked_at IS NULL AND expires_at > NOW() AND absolute_expires_at > NOW()
	`

	tag, err := s.pool.Exec(ctx, q, id, expiresAt)
	if err == nil && tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

func (s *Store) RevokeSession(ctx context.Context, id uuid.UUID) error {
	const q = `
		UPDATE sessions
		SET revoked_at = NOW()
		WHERE id = $1 AND revoked_at IS NULL
	`

	_, err := s.pool.Exec(ctx, q, id)
	return err
}

func (s *Store) RevokeAllUserSessions(ctx context.Context, userID uuid.UUID) error {
	const q = `
		UPDATE sessions
		SET revoked_at = NOW()
		WHERE user_id = $1 AND revoked_at IS NULL
	`

	_, err := s.pool.Exec(ctx, q, userID)
	return err
}

func (s *Store) RevokeUserSessionsExcept(ctx context.Context, userID, keepID uuid.UUID) error {
	const q = `
		UPDATE sessions
		SET revoked_at = NOW()
		WHERE user_id = $1 AND id <> $2 AND revoked_at IS NULL
	`

	_, err := s.pool.Exec(ctx, q, userID, keepID)
	return err
}

// RevokeSessionsForDisabledOIDCIssuers uses issuer identity, not mutable aliases.
// Call only after all configured providers have initialized successfully.
func (s *Store) RevokeSessionsForDisabledOIDCIssuers(ctx context.Context, enabledIssuers []string) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return 0, err
	}
	// An empty Go slice must be represented as an empty PostgreSQL array, not NULL.
	if enabledIssuers == nil {
		enabledIssuers = []string{}
	}
	tag, err := tx.Exec(ctx, `UPDATE sessions s SET revoked_at=NOW() WHERE s.auth_provider='oidc' AND s.revoked_at IS NULL AND (s.user_identity_id IS NULL OR NOT EXISTS (SELECT 1 FROM user_identities i WHERE i.id=s.user_identity_id AND i.user_id=s.user_id AND i.state='active' AND i.issuer=ANY($1::text[])))`, enabledIssuers)
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *Store) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	const q = `
		DELETE FROM sessions
		WHERE expires_at < NOW() OR revoked_at IS NOT NULL
	`

	tag, err := s.pool.Exec(ctx, q)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func scanSession(row pgx.Row) (*Session, error) {
	var sess Session
	err := row.Scan(
		&sess.ID, &sess.UserID, &sess.TokenHash, &sess.AuthProvider, &sess.OIDCProviderID, &sess.UserIdentityID, &sess.UserAgent, &sess.ClientIP,
		&sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt, &sess.AbsoluteExpiresAt, &sess.RevokedAt,
	)
	if err != nil {
		return nil, err
	}
	return &sess, nil
}
