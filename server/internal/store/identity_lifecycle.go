package store

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

var ErrInvalidIdentityTransition = errors.New("invalid identity lifecycle transition")

// AdminIdentityTransition atomically changes a reserved issuer/subject after a
// scope-bound administrator proof. Release is the only operation that permits
// later reassignment or automatic provisioning.
func (s *Store) AdminIdentityTransition(ctx context.Context, identityID, actorID, sessionID uuid.UUID, action string, availability AuthAvailability) error {
	if action != "revoke" && action != "restore" && action != "release" {
		return ErrInvalidIdentityTransition
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return err
	}
	var actorName string
	err = tx.QueryRow(ctx, `SELECT name FROM users WHERE id=$1 AND role='admin' AND disabled_at IS NULL FOR UPDATE`, actorID).Scan(&actorName)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRecentAuthenticationRequired
	}
	if err != nil {
		return err
	}
	if err = consumeReauthenticationTx(ctx, tx, actorID, sessionID, ReauthIdentityAdmin); err != nil {
		return err
	}
	identity, err := scanIdentity(tx.QueryRow(ctx, `SELECT `+identityColumns+` FROM user_identities WHERE id=$1 FOR UPDATE`, identityID))
	if err != nil {
		return err
	}
	if identity == nil {
		return pgx.ErrNoRows
	}
	switch action {
	case "revoke":
		if identity.State == IdentityRevoked {
			return ErrInvalidIdentityTransition
		}
		if identity.State == IdentityActive && identity.UserID != uuid.Nil {
			user, err := getUserByIDTx(ctx, tx, identity.UserID)
			if err != nil {
				return err
			}
			if user != nil && user.Role == RoleAdmin && user.DisabledAt == nil {
				var others int
				if err = tx.QueryRow(ctx, `SELECT count(*) FROM user_identities WHERE user_id=$1 AND id<>$2 AND state='active' AND issuer=ANY($3::text[])`, user.ID, identity.ID, availability.Issuers).Scan(&others); err != nil {
					return err
				}
				address, parseErr := mail.ParseAddress(user.Email)
				local := false
				if availability.LocalEnabled && user.PasswordHash != nil && parseErr == nil && address.Name == "" && strings.EqualFold(address.Address, user.Email) {
					_, hashErr := bcrypt.Cost([]byte(*user.PasswordHash))
					if hashErr == nil {
						if err = tx.QueryRow(ctx, `SELECT locked_until IS NULL OR locked_until<=NOW() FROM users WHERE id=$1`, user.ID).Scan(&local); err != nil {
							return err
						}
					}
				}
				if others == 0 && !local {
					if err = ensureNotLastEnabledAdminTx(ctx, tx, user.ID, availability); err != nil {
						return err
					}
				}
			}
		}
		_, err = tx.Exec(ctx, `UPDATE user_identities SET state='revoked',email=NULL,email_verified=NULL,preferred_username=NULL,tenant_id=NULL,object_id=NULL,updated_at=NOW() WHERE id=$1`, identityID)
	case "restore":
		if identity.State != IdentityRevoked || identity.UserID == uuid.Nil {
			return ErrInvalidIdentityTransition
		}
		var enabled bool
		err = tx.QueryRow(ctx, `SELECT disabled_at IS NULL FROM users WHERE id=$1 FOR UPDATE`, identity.UserID).Scan(&enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidIdentityTransition
		}
		if err != nil {
			return err
		}
		if !enabled {
			return ErrInvalidIdentityTransition
		}
		_, err = tx.Exec(ctx, `UPDATE user_identities SET state='active',updated_at=NOW() WHERE id=$1`, identityID)
	case "release":
		if identity.State == IdentityActive {
			return ErrInvalidIdentityTransition
		}
		_, err = tx.Exec(ctx, `DELETE FROM user_identities WHERE id=$1`, identityID)
	}
	if err != nil {
		return err
	}
	revoked := int64(0)
	if action == "revoke" {
		tag, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at=NOW() WHERE user_identity_id=$1 AND revoked_at IS NULL`, identityID)
		if err != nil {
			return err
		}
		revoked = tag.RowsAffected()
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events (action,resource_type,resource_id,actor_user_id,actor_name,actor_role,auth_method,request_method,request_path,response_status,metadata) VALUES ($1,'user_identity',$2,$3,$4,'admin','session','POST','/api/v1/identities/lifecycle',204,jsonb_build_object('provider_id',$5::text,'target_user_id',NULLIF($6::uuid::text,'00000000-0000-0000-0000-000000000000'),'revoked_sessions',$7::bigint))`, "identity."+action, identityID, actorID, actorName, identity.ProviderID, identity.UserID, revoked)
	if err != nil {
		return fmt.Errorf("record identity lifecycle audit: %w", err)
	}
	return tx.Commit(ctx)
}

// ListIdentityReservations exposes inactive reservations, including those whose
// original account was deleted, to administrators with bounded pagination.
func (s *Store) ListIdentityReservations(ctx context.Context, limit, offset int) ([]UserIdentity, int64, error) {
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM user_identities WHERE state<>'active'`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+identityColumns+` FROM user_identities WHERE state<>'active' ORDER BY created_at DESC,id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	identities := []UserIdentity{}
	for rows.Next() {
		identity, err := scanIdentity(rows)
		if err != nil {
			return nil, 0, err
		}
		identities = append(identities, *identity)
	}
	return identities, total, rows.Err()
}

// AdminRevokeUserSessions revokes a user's sessions and records the action in
// the same transaction, after consuming the administrator's scoped proof.
func (s *Store) AdminRevokeUserSessions(ctx context.Context, targetID, actorID, sessionID uuid.UUID) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return 0, err
	}
	var name string
	if err = tx.QueryRow(ctx, `SELECT name FROM users WHERE id=$1 AND role='admin' AND disabled_at IS NULL FOR UPDATE`, actorID).Scan(&name); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrRecentAuthenticationRequired
		}
		return 0, err
	}
	if err = consumeReauthenticationTx(ctx, tx, actorID, sessionID, ReauthIdentityAdmin); err != nil {
		return 0, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1)`, targetID).Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, pgx.ErrNoRows
	}
	tag, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at=NOW() WHERE user_id=$1 AND revoked_at IS NULL`, targetID)
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events (action,resource_type,resource_id,actor_user_id,actor_name,actor_role,auth_method,request_method,request_path,response_status,metadata) VALUES ('session.revoke','user',$1,$2,$3,'admin','session','POST','/api/v1/users/sessions/revoke',204,jsonb_build_object('revoked_sessions',$4::bigint))`, targetID, actorID, name, tag.RowsAffected())
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
