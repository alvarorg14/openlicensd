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

var ErrRecentAuthenticationRequired = errors.New("recent authentication required")
var ErrLastAuthenticationMethod = errors.New("cannot remove the last usable authentication method")

// LinkVerifiedIdentity links an externally verified identity to the initiating recent session atomically.
func (s *Store) LinkVerifiedIdentity(ctx context.Context, userID, sessionID uuid.UUID, identity UserIdentity) (*UserIdentity, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return nil, err
	}
	user, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id=$1 FOR UPDATE`, userID))
	if err != nil {
		return nil, err
	}
	if user.DisabledAt != nil {
		return nil, ErrRecentAuthenticationRequired
	}
	if err = consumeReauthenticationTx(ctx, tx, userID, sessionID, ReauthIdentityLink); err != nil {
		return nil, err
	}
	linked, err := scanIdentity(tx.QueryRow(ctx, `INSERT INTO user_identities (user_id,provider_id,issuer,subject,email,email_verified,preferred_username,tenant_id,object_id,last_login_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NOW()) ON CONFLICT (issuer,subject) DO UPDATE SET state='active',provider_id=EXCLUDED.provider_id,email=EXCLUDED.email,email_verified=EXCLUDED.email_verified,preferred_username=EXCLUDED.preferred_username,tenant_id=EXCLUDED.tenant_id,object_id=EXCLUDED.object_id,last_login_at=NOW(),updated_at=NOW() WHERE user_identities.user_id=EXCLUDED.user_id AND user_identities.state='detached' RETURNING `+identityColumns, userID, identity.ProviderID, identity.Issuer, identity.Subject, identity.Email, identity.EmailVerified, identity.PreferredUsername, identity.TenantID, identity.ObjectID))
	if err != nil {
		return nil, mapInsertError(err)
	}
	if linked == nil {
		return nil, ErrConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events (action,resource_type,resource_id,actor_user_id,actor_name,actor_role,auth_method,request_method,request_path,response_status,metadata) VALUES ('identity.link','user_identity',$1,$2,$3,$4,'session','POST','/api/v1/auth/identities/confirm',201,jsonb_build_object('provider_id',$5::text,'target_user_id',$2::uuid::text))`, linked.ID, user.ID, user.Name, user.Role, identity.ProviderID)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return linked, nil
}

// UnlinkIdentity protects usable methods and revokes sessions established through the identity.
func (s *Store) UnlinkIdentity(ctx context.Context, userID, identityID uuid.UUID, enabledIssuers []string, localEnabled bool, actor *User, actorSessionID uuid.UUID, sessionID *uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return err
	}
	user, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id=$1 FOR UPDATE`, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return pgx.ErrNoRows
	}
	if err != nil {
		return err
	}
	if sessionID != nil {
		if user.DisabledAt != nil {
			return ErrRecentAuthenticationRequired
		}
		if err = consumeReauthenticationTx(ctx, tx, userID, *sessionID, ReauthIdentityUnlink); err != nil {
			return err
		}
	}

	if actor == nil {
		return fmt.Errorf("audit actor required")
	}
	if sessionID == nil {
		var name string
		var role Role
		var sid uuid.UUID
		err = tx.QueryRow(ctx, `SELECT u.name,u.role,s.id FROM users u JOIN sessions s ON s.user_id=u.id WHERE u.id=$1 AND u.disabled_at IS NULL AND u.role='admin' AND s.id=$2 AND s.revoked_at IS NULL AND s.expires_at>NOW() AND s.absolute_expires_at>NOW() FOR SHARE OF u`, actor.ID, actorSessionID).Scan(&name, &role, &sid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRecentAuthenticationRequired
		}
		if err != nil {
			return err
		}
		actor.Name = name
		actor.Role = role
		if err = consumeReauthenticationTx(ctx, tx, actor.ID, actorSessionID, ReauthIdentityAdmin); err != nil {
			return err
		}
	}
	identity, err := scanIdentity(tx.QueryRow(ctx, `SELECT `+identityColumns+` FROM user_identities WHERE id=$1 AND user_id=$2 FOR UPDATE`, identityID, userID))
	if err != nil {
		return err
	}
	if identity == nil || identity.State != IdentityActive {
		return pgx.ErrNoRows
	}
	var others int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM user_identities WHERE user_id=$1 AND id<>$2 AND state='active' AND issuer=ANY($3::text[])`, userID, identityID, enabledIssuers).Scan(&others); err != nil {
		return err
	}
	address, parseErr := mail.ParseAddress(user.Email)
	localUsable := false
	if localEnabled && user.PasswordHash != nil && parseErr == nil && address.Name == "" && strings.EqualFold(address.Address, user.Email) {
		_, hashErr := bcrypt.Cost([]byte(*user.PasswordHash))
		if hashErr == nil {
			if err = tx.QueryRow(ctx, `SELECT locked_until IS NULL OR locked_until <= NOW() FROM users WHERE id=$1`, userID).Scan(&localUsable); err != nil {
				return err
			}
		}
	}
	if others == 0 && !localUsable {
		return ErrLastAuthenticationMethod
	}
	if _, err = tx.Exec(ctx, `UPDATE sessions SET revoked_at=NOW() WHERE user_identity_id=$1 AND revoked_at IS NULL`, identityID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE user_identities SET state='detached',email=NULL,email_verified=NULL,preferred_username=NULL,tenant_id=NULL,object_id=NULL,updated_at=NOW() WHERE id=$1 AND user_id=$2 AND state='active'`, identityID, userID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events (action,resource_type,resource_id,actor_user_id,actor_name,actor_role,auth_method,request_method,request_path,response_status,metadata) VALUES ('identity.unlink','user_identity',$1,$2,$3,$4,$5,'DELETE','/api/v1/auth/identities',204,jsonb_build_object('provider_id',$6::text,'target_user_id',$7::uuid::text))`, identityID, actor.ID, actor.Name, actor.Role, "session", identity.ProviderID, userID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// AdminProvisionIdentity associates an operator-confirmed OIDC subject with a target account.
func (s *Store) AdminProvisionIdentity(ctx context.Context, targetID, actorID, sessionID uuid.UUID, identity UserIdentity) (*UserIdentity, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return nil, err
	}
	target, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id=$1 FOR UPDATE`, targetID))
	if err != nil {
		return nil, err
	}
	var actorName string
	var actorRole Role
	var sid uuid.UUID
	err = tx.QueryRow(ctx, `SELECT u.name,u.role,s.id FROM users u JOIN sessions s ON s.user_id=u.id WHERE u.id=$1 AND u.disabled_at IS NULL AND u.role='admin' AND s.id=$2 AND s.revoked_at IS NULL AND s.expires_at>NOW() AND s.absolute_expires_at>NOW() FOR SHARE OF u`, actorID, sessionID).Scan(&actorName, &actorRole, &sid)
	if errors.Is(err, pgx.ErrNoRows) || target.DisabledAt != nil {
		return nil, ErrRecentAuthenticationRequired
	}
	if err != nil {
		return nil, err
	}
	if err = consumeReauthenticationTx(ctx, tx, actorID, sessionID, ReauthIdentityAdmin); err != nil {
		return nil, err
	}
	linked, err := scanIdentity(tx.QueryRow(ctx, `INSERT INTO user_identities (user_id,provider_id,issuer,subject) VALUES ($1,$2,$3,$4) RETURNING `+identityColumns, targetID, identity.ProviderID, identity.Issuer, identity.Subject))
	if err != nil {
		return nil, mapInsertError(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events (action,resource_type,resource_id,actor_user_id,actor_name,actor_role,auth_method,request_method,request_path,response_status,metadata) VALUES ('identity.admin_link','user_identity',$1,$2,$3,$4,'session','POST','/api/v1/users/identities',201,jsonb_build_object('provider_id',$5::text,'target_user_id',$6::uuid::text))`, linked.ID, actorID, actorName, actorRole, identity.ProviderID, targetID)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return linked, nil
}
