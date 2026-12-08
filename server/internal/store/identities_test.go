package store_test

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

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
	session, err := st.CreateSession(ctx, user.ID, "legacy-session", store.AuthProviderOIDC, nil, nil, time.Now().Add(time.Hour))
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
	// Reapply the new schema migration after creating a legacy user, as on upgrade.
	for _, table := range []string{"legacy_oidc_identities_pending", "legacy_oidc_migration", "user_identities"} {
		if _, err = conn.Exec(ctx, `DROP TABLE `+pgx.Identifier{schema, table}.Sanitize()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = conn.Exec(ctx, `DELETE FROM `+pgx.Identifier{schema, "schema_migrations"}.Sanitize()+` WHERE version='016_user_identities.sql'`); err != nil {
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
	if got, err := st.GetSessionByTokenHash(ctx, "legacy-session"); err != nil || got == nil || got.ID != session.ID || got.UserID != user.ID || got.UserIdentityID != nil {
		t.Fatalf("historical session changed: %+v %v", got, err)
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
	first, err := st.CreateUserWithIdentity(ctx, "first-"+suffix+"@example.com", "First", store.RoleViewer, "https://first.example", subject)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, first.ID) //nolint:errcheck
	second, err := st.CreateUserWithIdentity(ctx, "second-"+suffix+"@example.com", "Second", store.RoleViewer, "https://second.example", subject)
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
