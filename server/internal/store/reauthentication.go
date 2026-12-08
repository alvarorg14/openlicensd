package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	ReauthIdentityLink   = "identity.link"
	ReauthIdentityUnlink = "identity.unlink"
	ReauthIdentityAdmin  = "identity.admin"
)

func ValidReauthenticationScope(scope string) bool {
	return scope == ReauthIdentityLink || scope == ReauthIdentityUnlink || scope == ReauthIdentityAdmin
}

// GrantLocalReauthentication stores a scope-bound proof only if the verified
// password hash, user and session are still current and the account is unlocked.
func (s *Store) GrantLocalReauthentication(ctx context.Context, userID, sessionID uuid.UUID, scope, verifiedHash string) error {
	if !ValidReauthenticationScope(scope) {
		return fmt.Errorf("invalid reauthentication scope")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return err
	}
	var valid bool
	if err = tx.QueryRow(ctx, `SELECT disabled_at IS NULL AND (locked_until IS NULL OR locked_until<=NOW()) AND COALESCE(password_hash=$2,FALSE) FROM users WHERE id=$1 FOR UPDATE`, userID, verifiedHash).Scan(&valid); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRecentAuthenticationRequired
		}
		return err
	}
	if !valid {
		return ErrRecentAuthenticationRequired
	}
	tag, err := tx.Exec(ctx, `UPDATE sessions SET reauthenticated_at=NOW(),reauthentication_scope=$3,reauthentication_method='local',reauthentication_identity_id=NULL WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL AND expires_at>NOW() AND absolute_expires_at>NOW()`, sessionID, userID, scope)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRecentAuthenticationRequired
	}
	return tx.Commit(ctx)
}

// GrantOIDCReauthentication validates the exact active identity and session
// after the caller has verified the provider's signed authentication time.
func (s *Store) GrantOIDCReauthentication(ctx context.Context, userID, sessionID, identityID uuid.UUID, scope string, authenticatedAt time.Time) error {
	if !ValidReauthenticationScope(scope) {
		return fmt.Errorf("invalid reauthentication scope")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return err
	}
	var userEnabled bool
	if err = tx.QueryRow(ctx, `SELECT disabled_at IS NULL FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&userEnabled); err != nil || !userEnabled {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return ErrRecentAuthenticationRequired
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT state='active' FROM user_identities WHERE id=$1 AND user_id=$2 FOR UPDATE`, identityID, userID).Scan(&active); err != nil || !active {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return ErrRecentAuthenticationRequired
	}
	tag, err := tx.Exec(ctx, `UPDATE sessions SET reauthenticated_at=LEAST($5::timestamptz,NOW()),reauthentication_scope=$3,reauthentication_method='oidc',reauthentication_identity_id=$4 WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL AND expires_at>NOW() AND absolute_expires_at>NOW() AND $5::timestamptz>NOW()-interval '5 minutes'`, sessionID, userID, scope, identityID, authenticatedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRecentAuthenticationRequired
	}
	return tx.Commit(ctx)
}

// RecentSession checks a scope-bound proof rather than application-session age.
func (s *Store) RecentSession(ctx context.Context, userID, sessionID uuid.UUID, scope string) (bool, error) {
	if !ValidReauthenticationScope(scope) {
		return false, nil
	}
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.id=$1 AND s.user_id=$2 AND s.revoked_at IS NULL AND s.expires_at>NOW() AND s.absolute_expires_at>NOW() AND s.reauthenticated_at>NOW()-interval '5 minutes' AND s.reauthentication_scope=$3 AND ((s.reauthentication_method='oidc' AND EXISTS (SELECT 1 FROM user_identities i WHERE i.id=s.reauthentication_identity_id AND i.user_id=u.id AND i.state='active')) OR (s.reauthentication_method='local' AND (u.locked_until IS NULL OR u.locked_until<=NOW()))) AND u.disabled_at IS NULL)`, sessionID, userID, scope).Scan(&ok)
	return ok, err
}

// consumeReauthenticationTx consumes one proof inside the protected mutation.
func consumeReauthenticationTx(ctx context.Context, tx pgx.Tx, userID, sessionID uuid.UUID, scope string) error {
	tag, err := tx.Exec(ctx, `UPDATE sessions s SET reauthenticated_at=NULL,reauthentication_scope=NULL,reauthentication_method=NULL,reauthentication_identity_id=NULL FROM users u WHERE s.id=$1 AND s.user_id=$2 AND u.id=s.user_id AND u.disabled_at IS NULL AND s.revoked_at IS NULL AND s.expires_at>NOW() AND s.absolute_expires_at>NOW() AND s.reauthenticated_at>NOW()-interval '5 minutes' AND s.reauthentication_scope=$3 AND ((s.reauthentication_method='oidc' AND EXISTS (SELECT 1 FROM user_identities i WHERE i.id=s.reauthentication_identity_id AND i.user_id=u.id AND i.state='active')) OR (s.reauthentication_method='local' AND (u.locked_until IS NULL OR u.locked_until<=NOW())))`, sessionID, userID, scope)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrRecentAuthenticationRequired
	}
	return nil
}
