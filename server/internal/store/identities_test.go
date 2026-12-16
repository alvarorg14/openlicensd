package store_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TestLegacyReleasedSchema applies the unchanged v1.0.0 migrations, seeds an
// old-format identity, and then opens the database with the current store.
func TestLegacyReleasedSchema(t *testing.T) {
	ctx := context.Background()
	rawURL := config.TestDatabaseURL(t)
	admin, err := pgx.Connect(ctx, rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx) //nolint:errcheck
	schema := "oidcrelease_" + uuid.New().String()[:8]
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, `DROP SCHEMA `+pgx.Identifier{schema}.Sanitize()+` CASCADE`) //nolint:errcheck
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx) //nolint:errcheck
	if _, err = conn.Exec(ctx, `CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	for _, file := range files {
		name := filepath.Base(file)
		if strings.Compare(name, "016_") >= 0 {
			break
		}
		content, readErr := os.ReadFile(file)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = conn.Exec(ctx, string(content)); err != nil {
			t.Fatalf("apply v1.0.0 migration %s: %v", name, err)
		}
		if _, err = conn.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES ($1)`, name); err != nil {
			t.Fatal(err)
		}
	}
	id := uuid.New()
	if _, err = conn.Exec(ctx, `INSERT INTO users (id,email,name,role,auth_provider,external_id) VALUES ($1,'release@example.com','Release User','admin','oidc','release-subject')`, id); err != nil {
		t.Fatal(err)
	}
	localID, linkedID, disabledID := uuid.New(), uuid.New(), uuid.New()
	linkedHash := "$2a$10$w6lsMGg4BZVLWv0dqUXT2eUWcWhbh99FIECbPlBNeE.pu089T5E/2"
	_, err = conn.Exec(ctx, `INSERT INTO users (id,email,name,role,auth_provider,external_id,password_hash,disabled_at) VALUES
		($1,'local@example.com','Local','admin','local',NULL,'local-hash',NULL),
		($2,'linked@example.com','Linked','operator','oidc','linked-subject',$4,NULL),
		($3,'disabled@example.com','Disabled','viewer','oidc','disabled-subject',NULL,NOW())`, localID, linkedID, disabledID, linkedHash)
	if err != nil {
		t.Fatal(err)
	}
	productID, policyID, licenseID, tokenID, machineID, auditID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO products(id,name,code) VALUES ($1,'Product','PRODUCT')`, []any{productID}},
		{`INSERT INTO policies(id,product_id,name) VALUES ($1,$2,'Policy')`, []any{policyID, productID}},
		{`INSERT INTO licenses(id,label,key_hash,key_prefix,product_id,policy_id,created_by) VALUES ($1,'License','hash','prefix',$2,$3,$4)`, []any{licenseID, productID, policyID, id}},
		{`INSERT INTO api_tokens(id,name,token_hash,token_prefix,role,created_by) VALUES ($1,'Token','token-hash','token','operator',$2)`, []any{tokenID, linkedID}},
		{`INSERT INTO license_machines(id,license_id,fingerprint) VALUES ($1,$2,'machine-fingerprint')`, []any{machineID, licenseID}},
		{`INSERT INTO audit_events(id,action,resource_type,resource_id,actor_user_id,actor_name,actor_role,auth_method,request_method,request_path,response_status) VALUES ($1,'license.create','license',$2,$3,'Release User','admin','session','POST','/api/v1/licenses',201)`, []any{auditID, licenseID, id}},
		{`INSERT INTO sessions(user_id,token_hash,auth_provider,expires_at) VALUES ($1,'old-oidc','oidc',NOW()+interval '1 hour'),($2,'old-local','local',NOW()+interval '1 hour')`, []any{id, localID}},
	} {
		if _, err = conn.Exec(ctx, query.sql, query.args...); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if count, err := st.MigrateLegacyOIDC(ctx, "https://accounts.google.com"); err != nil || count != 3 {
		t.Fatalf("backfill: count=%d err=%v", count, err)
	}
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, "https://accounts.google.com", "release-subject")
	if err != nil || identity == nil || identity.UserID != id {
		t.Fatalf("identity=%+v err=%v", identity, err)
	}
	user, err := st.GetUserByID(ctx, id)
	if err != nil || user == nil || user.Role != store.RoleAdmin {
		t.Fatalf("user=%+v err=%v", user, err)
	}
	for subject, wantID := range map[string]uuid.UUID{"linked-subject": linkedID, "disabled-subject": disabledID} {
		identity, err := st.GetIdentityByIssuerAndSubject(ctx, "https://accounts.google.com", subject)
		if err != nil || identity == nil || identity.UserID != wantID {
			t.Fatalf("identity %s=%+v err=%v", subject, identity, err)
		}
	}
	var preserved bool
	err = conn.QueryRow(ctx, `SELECT
		EXISTS(SELECT 1 FROM users WHERE id=$1 AND role='operator' AND password_hash=$11) AND
		EXISTS(SELECT 1 FROM users WHERE id=$2 AND role='admin' AND password_hash='local-hash') AND
		EXISTS(SELECT 1 FROM users WHERE id=$3 AND disabled_at IS NOT NULL) AND
		EXISTS(SELECT 1 FROM licenses WHERE id=$4 AND created_by=$5 AND product_id=$6 AND policy_id=$7) AND
		EXISTS(SELECT 1 FROM api_tokens WHERE id=$8 AND token_hash='token-hash' AND created_by=$1) AND
		EXISTS(SELECT 1 FROM sessions WHERE token_hash='old-oidc' AND revoked_at IS NOT NULL) AND
		EXISTS(SELECT 1 FROM sessions WHERE token_hash='old-local' AND revoked_at IS NULL) AND
		EXISTS(SELECT 1 FROM license_machines WHERE id=$9 AND license_id=$4 AND fingerprint='machine-fingerprint') AND
		EXISTS(SELECT 1 FROM audit_events WHERE id=$10 AND resource_id=$4 AND actor_user_id=$5) AND
		(SELECT completed FROM legacy_oidc_migration WHERE id=TRUE) AND
		NOT EXISTS(SELECT 1 FROM legacy_oidc_identities_pending)`, linkedID, localID, disabledID, licenseID, id, productID, policyID, tokenID, machineID, auditID, linkedHash).Scan(&preserved)
	if err != nil || !preserved {
		t.Fatalf("legacy data preservation=%t err=%v", preserved, err)
	}
	token, err := st.GetAPITokenByHash(ctx, "token-hash")
	if err != nil || token == nil || token.ID != tokenID || token.Role != store.RoleOperator {
		t.Fatalf("legacy API token=%+v err=%v", token, err)
	}
	if count, err := st.MigrateLegacyOIDC(ctx, "https://different.example.com"); err != nil || count != 0 {
		t.Fatalf("repeat backfill: count=%d err=%v", count, err)
	}
	if identity, err := st.GetIdentityByIssuerAndSubject(ctx, "https://different.example.com", "release-subject"); err != nil || identity != nil {
		t.Fatalf("repeat backfill remapped identity=%+v err=%v", identity, err)
	}
	linkedUser, err := st.GetUserByID(ctx, linkedID)
	if err != nil || linkedUser == nil {
		t.Fatalf("linked user=%+v err=%v", linkedUser, err)
	}
	linkedIdentity, err := st.GetIdentityByIssuerAndSubject(ctx, "https://accounts.google.com", "linked-subject")
	if err != nil || linkedIdentity == nil {
		t.Fatalf("linked identity=%+v err=%v", linkedIdentity, err)
	}
	localSession, err := st.CreateSession(ctx, linkedID, "post-upgrade-local-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = st.GrantLocalReauthentication(ctx, linkedID, localSession.ID, store.ReauthIdentityUnlink, linkedHash); err != nil {
		t.Fatal(err)
	}
	if err = st.UnlinkIdentity(ctx, linkedID, linkedIdentity.ID, []string{"https://accounts.google.com"}, true, linkedUser, localSession.ID, &localSession.ID); err != nil {
		t.Fatal(err)
	}
	if count, err := st.MigrateLegacyOIDC(ctx, "https://accounts.google.com"); err != nil || count != 0 {
		t.Fatalf("backfill after unlink: count=%d err=%v", count, err)
	}
	detached, err := st.GetIdentityByIssuerAndSubject(ctx, "https://accounts.google.com", "linked-subject")
	if err != nil || detached == nil || detached.ID != linkedIdentity.ID || detached.UserID != linkedID || detached.State != store.IdentityDetached {
		t.Fatalf("detached identity was not preserved: %+v err=%v", detached, err)
	}
}

// A private schema makes it possible to exercise the one-time schema snapshot.
func TestLegacyOIDCMigration(t *testing.T) {
	ctx := context.Background()
	rawURL := config.TestDatabaseURL(t)
	conn, err := pgx.Connect(ctx, rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx) //nolint:errcheck
	schema := "oidctest_" + uuid.New().String()[:8]
	if _, err = conn.Exec(ctx, `CREATE SCHEMA `+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, `DROP SCHEMA `+pgx.Identifier{schema}.Sanitize()+` CASCADE`) //nolint:errcheck
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	st, err := store.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// An empty installation can bootstrap its first administrator through Entra.
	ssoOnly := &config.Config{LocalLoginEnabled: false, OIDC: config.OIDCConfig{Enabled: true, AutoProvision: true, ProviderType: "entra", IdentityPolicy: "trusted_issuer", AdminObjectIDs: []string{"00000000-0000-4000-8000-000000000001"}}}
	if err := store.BootstrapAdmin(ctx, st, ssoOnly); err != nil {
		t.Fatalf("SSO-only bootstrap: %v", err)
	}
	if count, err := st.CountUsers(ctx); err != nil || count != 0 {
		t.Fatalf("bootstrap count=%d err=%v", count, err)
	}
	named := *ssoOnly
	named.OIDC = config.OIDCConfig{Enabled: true, Providers: []config.OIDCConfig{{ID: "entra", Enabled: true, AutoProvision: true, ProviderType: "entra", IdentityPolicy: "trusted_issuer", AdminObjectIDs: []string{"00000000-0000-4000-8000-000000000001"}}}}
	if err := store.BootstrapAdmin(ctx, st, &named); err != nil {
		t.Fatalf("named SSO-only bootstrap: %v", err)
	}
	subject := "legacy-subject"
	hash := "existing-hash"
	user, err := st.CreateUser(ctx, "legacy@example.com", "Legacy", &hash, store.RoleOperator, store.AuthProviderOIDC, &subject)
	if err != nil {
		t.Fatal(err)
	}
	adminSubject, disabledSubject := "legacy-admin", "legacy-disabled"
	admin, err := st.CreateUser(ctx, "admin@example.com", "Admin", nil, store.RoleAdmin, store.AuthProviderOIDC, &adminSubject)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := st.CreateUser(ctx, "disabled@example.com", "Disabled", nil, store.RoleViewer, store.AuthProviderOIDC, &disabledSubject)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SetUserDisabled(ctx, disabled.ID, true); err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `INSERT INTO `+pgx.Identifier{schema, "sessions"}.Sanitize()+` (user_id, token_hash, auth_provider, expires_at, absolute_expires_at) VALUES ($1, 'legacy-session', 'oidc', NOW() + INTERVAL '1 hour', NOW() + INTERVAL '1 hour')`, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	token, err := st.CreateAPIToken(ctx, "legacy token", "legacy-token-hash", "prefix", store.RoleOperator, &user.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	product, err := st.CreateProduct(ctx, "Legacy product", "legacy-product", nil)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := st.CreatePolicy(ctx, product.ID, "Legacy policy", nil, nil, store.ExpirationOnCreation, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	license, err := st.CreateLicense(ctx, "Legacy license", "legacy-key-hash", "prefix", product.ID, policy.ID, nil, nil, &user.ID)
	if err != nil {
		t.Fatal(err)
	}
	// This fixture replays migration 016; detach the later session foreign key in its isolated schema.
	if _, err = conn.Exec(ctx, `ALTER TABLE `+pgx.Identifier{schema, "sessions"}.Sanitize()+` DROP CONSTRAINT sessions_user_identity_id_fkey`); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, `ALTER TABLE `+pgx.Identifier{schema, "sessions"}.Sanitize()+` DROP CONSTRAINT sessions_reauthentication_identity_id_fkey`); err != nil {
		t.Fatal(err)
	}
	// Reapply the new schema migration after creating a legacy user, as on upgrade.
	for _, table := range []string{"legacy_oidc_identities_pending", "legacy_oidc_migration", "user_identities"} {
		if _, err = conn.Exec(ctx, `DROP TABLE `+pgx.Identifier{schema, table}.Sanitize()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = conn.Exec(ctx, `DELETE FROM `+pgx.Identifier{schema, "schema_migrations"}.Sanitize()+` WHERE version IN ('016_user_identities.sql', '021_identity_lifecycle.sql')`); err != nil {
		t.Fatal(err)
	}
	if err = st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = st.MigrateLegacyOIDC(ctx, ""); !errors.Is(err, store.ErrLegacyOIDCMigration) {
		t.Fatalf("missing issuer: %v", err)
	}
	other, err := st.CreateUser(ctx, "other@example.com", "Other", nil, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	conflict, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: other.ID, ProviderID: "default", Issuer: "https://issuer.example", Subject: subject})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.MigrateLegacyOIDC(ctx, "https://issuer.example"); err == nil {
		t.Fatal("expected ownership conflict")
	}
	if _, err = conn.Exec(ctx, `DELETE FROM `+pgx.Identifier{schema, "user_identities"}.Sanitize()+` WHERE id=$1`, conflict.ID); err != nil {
		t.Fatal(err)
	}
	// Simulate an unexpected database rule suppressing a backfill row. The
	// completion marker and pending snapshot must survive the failed attempt.
	fn := pgx.Identifier{schema, "suppress_identity"}.Sanitize()
	table := pgx.Identifier{schema, "user_identities"}.Sanitize()
	if _, err = conn.Exec(ctx, `CREATE FUNCTION `+fn+`() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$`); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, `CREATE TRIGGER suppress_identity BEFORE INSERT ON `+table+` FOR EACH ROW EXECUTE FUNCTION `+fn+`()`); err != nil {
		t.Fatal(err)
	}
	if _, err = st.MigrateLegacyOIDC(ctx, "https://issuer.example"); err == nil {
		t.Fatal("expected incomplete backfill failure")
	}
	var completed bool
	var pending int
	if err = conn.QueryRow(ctx, `SELECT completed, (SELECT count(*) FROM `+pgx.Identifier{schema, "legacy_oidc_identities_pending"}.Sanitize()+`) FROM `+pgx.Identifier{schema, "legacy_oidc_migration"}.Sanitize()).Scan(&completed, &pending); err != nil || completed || pending != 3 {
		t.Fatalf("failed backfill: completed=%v pending=%d err=%v", completed, pending, err)
	}
	if _, err = conn.Exec(ctx, `DROP TRIGGER suppress_identity ON `+table); err != nil {
		t.Fatal(err)
	}
	const workers = 4
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := st.MigrateLegacyOIDC(ctx, "https://issuer.example"); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, "https://issuer.example", subject)
	if err != nil || identity == nil || identity.UserID != user.ID || identity.EmailVerified != nil {
		t.Fatalf("identity=%+v err=%v", identity, err)
	}
	saved, err := st.GetUserByID(ctx, user.ID)
	if err != nil || saved.Role != user.Role || saved.PasswordHash == nil || *saved.PasswordHash != hash || saved.Email != user.Email {
		t.Fatalf("user changed: %+v %v", saved, err)
	}
	for _, fixture := range []struct {
		subject  string
		id       uuid.UUID
		role     store.Role
		disabled bool
	}{{adminSubject, admin.ID, store.RoleAdmin, false}, {disabledSubject, disabled.ID, store.RoleViewer, true}} {
		migrated, err := st.GetIdentityByIssuerAndSubject(ctx, "https://issuer.example", fixture.subject)
		if err != nil || migrated == nil || migrated.UserID != fixture.id {
			t.Fatalf("identity %s: %+v %v", fixture.subject, migrated, err)
		}
		saved, err := st.GetUserByID(ctx, fixture.id)
		if err != nil || saved == nil || saved.Role != fixture.role || (saved.DisabledAt != nil) != fixture.disabled {
			t.Fatalf("user %s: %+v %v", fixture.subject, saved, err)
		}
	}
	if got, err := st.GetSessionByTokenHash(ctx, "legacy-session"); err != nil || got != nil {
		t.Fatalf("unattributed historical OIDC session was not revoked: %+v %v", got, err)
	}
	if got, err := st.GetAPITokenByHash(ctx, "legacy-token-hash"); err != nil || got == nil || got.ID != token.ID {
		t.Fatalf("API token changed: %+v %v", got, err)
	}
	if got, err := st.GetLicenseByID(ctx, license.ID); err != nil || got == nil || got.ID != license.ID || got.CreatedBy == nil || *got.CreatedBy != user.ID {
		t.Fatalf("license changed: %+v %v", got, err)
	}
	if count, err := st.MigrateLegacyOIDC(ctx, ""); err != nil || count != 0 {
		t.Fatalf("removing migration setting: %d %v", count, err)
	}
	if _, err = conn.Exec(ctx, `DELETE FROM `+pgx.Identifier{schema, "user_identities"}.Sanitize()+` WHERE id=$1`, identity.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = st.MigrateLegacyOIDC(ctx, "https://other.example"); err != nil {
		t.Fatal(err)
	}
	identity, err = st.GetIdentityByIssuerAndSubject(ctx, "https://issuer.example", subject)
	if err != nil || identity != nil {
		t.Fatalf("identity resurrected: %+v %v", identity, err)
	}
}

func TestIssuerScopedIdentities(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	suffix := uuid.NewString()
	subject := "subject-" + suffix
	first, err := createUserWithIdentity(ctx, st, "first-"+suffix+"@example.com", "First", store.RoleViewer, "https://first.example", subject)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, first.ID) //nolint:errcheck
	second, err := createUserWithIdentity(ctx, st, "second-"+suffix+"@example.com", "Second", store.RoleViewer, "https://second.example", subject)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, second.ID) //nolint:errcheck
	for _, tc := range []struct {
		issuer string
		userID uuid.UUID
	}{{"https://first.example", first.ID}, {"https://second.example", second.ID}} {
		identity, err := st.GetIdentityByIssuerAndSubject(ctx, tc.issuer, subject)
		if err != nil || identity == nil || identity.UserID != tc.userID {
			t.Fatalf("identity=%+v err=%v", identity, err)
		}
	}
	if _, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: second.ID, ProviderID: "default", Issuer: "https://first.example", Subject: subject}); err == nil {
		t.Fatal("identity ownership overwritten")
	}
}
