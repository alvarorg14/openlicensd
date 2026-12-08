package store

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

// ErrLegacyOIDCMigration indicates that historical OIDC identities require operator action.
var ErrLegacyOIDCMigration = errors.New("legacy OIDC identities require migration: configure OPENLICENSD_OIDC_LEGACY_ISSUER with the confirmed historical issuer")
var ErrIdentityInactive = errors.New("external identity is detached or revoked")

const (
	IdentityActive   = "active"
	IdentityDetached = "detached"
	IdentityRevoked  = "revoked"
)

// LegacyOIDCPendingCount reports how many historical identities still need backfill.
func (s *Store) LegacyOIDCPendingCount(ctx context.Context) (int64, error) {
	var count int64
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM legacy_oidc_identities_pending`).Scan(&count)
	return count, err
}

// HasPotentialOIDCAdminLogin checks configured issuer associations, not IdP
// availability, access policies, or whether the account can authenticate.
func (s *Store) HasPotentialOIDCAdminLogin(ctx context.Context, issuers []string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users u JOIN user_identities i ON i.user_id=u.id WHERE u.role='admin' AND u.disabled_at IS NULL AND i.state='active' AND i.issuer=ANY($1::text[]))`, issuers).Scan(&exists)
	return exists, err
}

type UserIdentity struct {
	ID, UserID                                   uuid.UUID
	ProviderID, Issuer, Subject, State           string
	Email, PreferredUsername, TenantID, ObjectID *string
	EmailVerified                                *bool
	CreatedAt, UpdatedAt                         time.Time
	LastLoginAt                                  *time.Time
}

const identityColumns = `id, COALESCE(user_id, '00000000-0000-0000-0000-000000000000'::uuid), provider_id, issuer, subject, state, email, email_verified, preferred_username, tenant_id, object_id, created_at, updated_at, last_login_at`

func scanIdentity(row pgx.Row) (*UserIdentity, error) {
	var i UserIdentity
	err := row.Scan(&i.ID, &i.UserID, &i.ProviderID, &i.Issuer, &i.Subject, &i.State, &i.Email, &i.EmailVerified, &i.PreferredUsername, &i.TenantID, &i.ObjectID, &i.CreatedAt, &i.UpdatedAt, &i.LastLoginAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &i, err
}
func (s *Store) GetIdentityByIssuerAndSubject(ctx context.Context, issuer, subject string) (*UserIdentity, error) {
	return scanIdentity(s.pool.QueryRow(ctx, `SELECT `+identityColumns+` FROM user_identities WHERE issuer=$1 AND subject=$2`, issuer, subject))
}
func (s *Store) GetIdentityByID(ctx context.Context, id uuid.UUID) (*UserIdentity, error) {
	return scanIdentity(s.pool.QueryRow(ctx, `SELECT `+identityColumns+` FROM user_identities WHERE id=$1`, id))
}
func (s *Store) ListUserIdentities(ctx context.Context, id uuid.UUID) ([]UserIdentity, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+identityColumns+` FROM user_identities WHERE user_id=$1 ORDER BY created_at, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []UserIdentity
	for rows.Next() {
		i, err := scanIdentity(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *i)
	}
	return result, rows.Err()
}
func (s *Store) CreateUserIdentity(ctx context.Context, i UserIdentity) (*UserIdentity, error) {
	result, err := scanIdentity(s.pool.QueryRow(ctx, `INSERT INTO user_identities (user_id,provider_id,issuer,subject,email,email_verified,preferred_username,tenant_id,object_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+identityColumns, i.UserID, i.ProviderID, i.Issuer, i.Subject, i.Email, i.EmailVerified, i.PreferredUsername, i.TenantID, i.ObjectID))
	if err != nil {
		return nil, mapInsertError(err)
	}
	return result, nil
}
func (s *Store) UpdateIdentityProfile(ctx context.Context, id uuid.UUID, email *string, verified *bool, username, tenantID, objectID *string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE user_identities SET email=$2,email_verified=$3,preferred_username=$4,tenant_id=$5,object_id=$6,updated_at=NOW() WHERE id=$1 AND state='active'`, id, email, verified, username, tenantID, objectID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrIdentityInactive
	}
	return err
}
func (s *Store) UpdateIdentityLastLogin(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `UPDATE user_identities SET last_login_at=NOW(),updated_at=NOW() WHERE id=$1 AND state='active'`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrIdentityInactive
	}
	return err
}
func (s *Store) CreateUserWithIdentity(ctx context.Context, email, name string, role Role, issuer, subject string) (*User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return nil, err
	}
	u, err := scanUser(tx.QueryRow(ctx, `INSERT INTO users (email,name,role,auth_provider) VALUES ($1,$2,$3,'oidc') RETURNING `+userColumns, strings.ToLower(strings.TrimSpace(email)), name, role))
	if err != nil {
		return nil, mapInsertError(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO user_identities (user_id,provider_id,issuer,subject,email,email_verified) VALUES ($1,'default',$2,$3,$4,TRUE)`, u.ID, issuer, subject, email)
	if err != nil {
		return nil, mapInsertError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return u, nil
}

// ProvisionOIDCUser atomically creates an account and its observed identity.
func (s *Store) ProvisionOIDCUser(ctx context.Context, accountEmail *string, name string, role Role, identity UserIdentity) (*User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return nil, err
	}
	u, err := scanUser(tx.QueryRow(ctx, `INSERT INTO users (email,name,role,auth_provider) VALUES ($1,$2,$3,'oidc') RETURNING `+userColumns, accountEmail, name, role))
	if err != nil {
		return nil, mapInsertError(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO user_identities (user_id,provider_id,issuer,subject,email,email_verified,preferred_username,tenant_id,object_id) VALUES ($1,COALESCE(NULLIF($9,''),'default'),$2,$3,$4,$5,$6,$7,$8)`, u.ID, identity.Issuer, identity.Subject, identity.Email, identity.EmailVerified, identity.PreferredUsername, identity.TenantID, identity.ObjectID, identity.ProviderID)
	if err != nil {
		return nil, mapInsertError(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return u, nil
}

// MigrateLegacyOIDC serializes and atomically completes the one-time snapshot backfill.
func (s *Store) MigrateLegacyOIDC(ctx context.Context, issuer string) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLockID); err != nil {
		return 0, err
	}
	var completed bool
	if err = tx.QueryRow(ctx, `SELECT completed FROM legacy_oidc_migration WHERE id=TRUE FOR UPDATE`).Scan(&completed); err != nil {
		return 0, err
	}
	if completed {
		return 0, nil
	}
	var count, invalid int64
	if err = tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE subject IS NULL OR btrim(subject)='') FROM legacy_oidc_identities_pending`).Scan(&count, &invalid); err != nil {
		return 0, err
	}
	if invalid > 0 {
		return 0, fmt.Errorf("legacy OIDC migration: %d historical identities have missing subjects; administrator repair required", invalid)
	}
	if count > 0 {
		if issuer == "" {
			return 0, ErrLegacyOIDCMigration
		}
		u, parseErr := url.Parse(issuer)
		if parseErr != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.TrimSpace(issuer) != issuer {
			return 0, fmt.Errorf("OPENLICENSD_OIDC_LEGACY_ISSUER must be an absolute HTTPS issuer URL without query or fragment")
		}
		var conflict bool
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM legacy_oidc_identities_pending p JOIN user_identities i ON i.issuer=$1 AND i.subject=p.subject WHERE i.user_id<>p.user_id)`, issuer).Scan(&conflict)
		if err != nil {
			return 0, err
		}
		if conflict {
			return 0, fmt.Errorf("legacy OIDC migration: identity ownership conflict; administrator repair required")
		}
		_, err = tx.Exec(ctx, `INSERT INTO user_identities (user_id,provider_id,issuer,subject) SELECT p.user_id,'default',$1,p.subject FROM legacy_oidc_identities_pending p WHERE NOT EXISTS (SELECT 1 FROM user_identities i WHERE i.issuer=$1 AND i.subject=p.subject AND i.user_id=p.user_id)`, issuer)
		if err != nil {
			return 0, fmt.Errorf("legacy OIDC migration backfill failed; administrator repair required")
		}
		var missing int64
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM legacy_oidc_identities_pending p WHERE NOT EXISTS (SELECT 1 FROM user_identities i WHERE i.issuer=$1 AND i.subject=p.subject AND i.user_id=p.user_id)`, issuer).Scan(&missing); err != nil {
			return 0, err
		}
		if missing != 0 {
			return 0, fmt.Errorf("legacy OIDC migration: %d identities lack their expected owner; administrator repair required", missing)
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM legacy_oidc_identities_pending`); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE legacy_oidc_migration SET completed=TRUE WHERE id=TRUE`); err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return count, nil
}

// HasUsableLocalLogin checks whether an enabled user has a local password.
func (s *Store) HasUsableLocalLogin(ctx context.Context) (bool, error) {
	return s.hasUsableLocalLogin(ctx, false)
}

// HasUsableLocalAdminLogin checks account state and credential structure; it
// cannot determine whether anyone knows the password.
func (s *Store) HasUsableLocalAdminLogin(ctx context.Context) (bool, error) {
	return s.hasUsableLocalLogin(ctx, true)
}

func (s *Store) hasUsableLocalLogin(ctx context.Context, adminOnly bool) (bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(email, ''), password_hash FROM users WHERE password_hash IS NOT NULL AND disabled_at IS NULL AND (locked_until IS NULL OR locked_until <= NOW()) AND (NOT $1 OR role='admin')`, adminOnly)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var email, hash string
		if err := rows.Scan(&email, &hash); err != nil {
			return false, err
		}
		address, parseErr := mail.ParseAddress(email)
		_, hashErr := bcrypt.Cost([]byte(hash))
		if parseErr == nil && address.Name == "" && address.Address == email && hashErr == nil {
			return true, nil
		}
	}
	return false, rows.Err()
}

// LinkOIDCByEmail atomically links only an enabled local account with no external identities.
func (s *Store) LinkOIDCByEmail(ctx context.Context, userID uuid.UUID, i UserIdentity) (*User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if err = lockAdminLifecycle(ctx, tx); err != nil {
		return nil, err
	}
	u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id=$1 FOR UPDATE`, userID))
	if err != nil {
		return nil, err
	}
	if u.DisabledAt != nil || u.AuthProvider != AuthProviderLocal || u.PasswordHash == nil || i.Email == nil || !strings.EqualFold(u.Email, *i.Email) {
		return nil, fmt.Errorf("account cannot be linked")
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_identities WHERE user_id=$1)`, userID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, fmt.Errorf("account cannot be linked")
	}
	_, err = tx.Exec(ctx, `INSERT INTO user_identities (user_id,provider_id,issuer,subject,email,email_verified,preferred_username,tenant_id,object_id) VALUES ($1,COALESCE(NULLIF($9,''),'default'),$2,$3,$4,$5,$6,$7,$8)`, userID, i.Issuer, i.Subject, i.Email, i.EmailVerified, i.PreferredUsername, i.TenantID, i.ObjectID, i.ProviderID)
	if err != nil {
		return nil, mapInsertError(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events (action,resource_type,resource_id,actor_user_id,actor_name,actor_role,auth_method,request_method,request_path,response_status) VALUES ('identity.link','user',$1,$1,$2,$3,'session','GET','/api/v1/auth/oidc/callback',302)`, u.ID, u.Name, u.Role)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return u, nil
}

// SyncOIDCIdentityProfile updates observed claims only while the same active
// identity still belongs to the enabled user. The lifecycle lock serializes
// this update with detach, revocation and account deletion.
func (s *Store) SyncOIDCIdentityProfile(ctx context.Context, userID, identityID uuid.UUID, name string, picture, email *string, verified *bool, username, tenantID, objectID *string) (*User, error) {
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
		return nil, ErrIdentityInactive
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT state='active' FROM user_identities WHERE id=$1 AND user_id=$2 FOR UPDATE`, identityID, userID).Scan(&active); err != nil {
		return nil, err
	}
	if !active {
		return nil, ErrIdentityInactive
	}
	user, err := scanUser(tx.QueryRow(ctx, `UPDATE users SET name=$2,picture_url=COALESCE($3,picture_url),updated_at=NOW() WHERE id=$1 RETURNING `+userColumns, userID, name, picture))
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE user_identities SET email=$2,email_verified=$3,preferred_username=$4,tenant_id=$5,object_id=$6,last_login_at=NOW(),updated_at=NOW() WHERE id=$1`, identityID, email, verified, username, tenantID, objectID)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return user, nil
}
