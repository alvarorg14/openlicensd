package store_test

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func isolatedRecoveryStore(t *testing.T) (*store.Store, *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	rawURL := config.TestDatabaseURL(t)
	admin, err := pgx.Connect(ctx, rawURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := "recovery_" + uuid.NewString()[:8]
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	st, err := store.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close(ctx)
		st.Close()
		_, _ = admin.Exec(ctx, `DROP SCHEMA `+pgx.Identifier{schema}.Sanitize()+` CASCADE`)
		_ = admin.Close(ctx)
	}) //nolint:errcheck
	return st, conn
}

func TestProviderIndependentAdminBootstrap(t *testing.T) {
	st, _ := isolatedRecoveryStore(t)
	cases := []struct {
		name     string
		provider config.OIDCConfig
		valid    bool
	}{
		{"google subject", config.OIDCConfig{Enabled: true, AutoProvision: true, ProviderType: "google", AdminSubjects: []string{"stable-subject"}}, true},
		{"google email", config.OIDCConfig{Enabled: true, AutoProvision: true, ProviderType: "google", EmailAuthority: "google", AdminEmails: []string{"admin@example.com"}}, true},
		{"entra object", config.OIDCConfig{Enabled: true, AutoProvision: true, ProviderType: "entra", AdminObjectIDs: []string{"00000000-0000-4000-8000-000000000001"}}, true},
		{"generic subject", config.OIDCConfig{Enabled: true, AutoProvision: true, ProviderType: "generic", AdminSubjects: []string{"case-sensitive"}}, true},
		{"role mapping", config.OIDCConfig{Enabled: true, AutoProvision: true, RoleMappingClaim: "roles", RoleMapping: map[string]string{"admins": "admin"}}, true},
		{"no selector", config.OIDCConfig{Enabled: true, AutoProvision: true, DefaultRole: "admin"}, false},
		{"disabled provisioning", config.OIDCConfig{Enabled: true, AdminSubjects: []string{"subject"}}, false},
		{"unusable email", config.OIDCConfig{Enabled: true, AutoProvision: true, EmailAuthority: "none", AdminEmails: []string{"admin@example.com"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{OIDC: config.OIDCConfig{Enabled: true, Providers: []config.OIDCConfig{tc.provider}}}
			err := store.BootstrapAdmin(context.Background(), st, cfg)
			if (err == nil) != tc.valid {
				t.Fatalf("bootstrap error=%v", err)
			}
			count, err := st.CountUsers(context.Background())
			if err != nil || count != 0 {
				t.Fatalf("users=%d error=%v", count, err)
			}
		})
	}
}

func TestRecoverAdminIsExplicitAtomicAndAudited(t *testing.T) {
	ctx := context.Background()
	st, conn := isolatedRecoveryStore(t)
	viewer, err := st.CreateUser(ctx, "existing@example.com", "Existing", nil, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("recovery-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.RecoverAdmin(ctx, viewer.Email, "No Promotion", hash); err == nil {
		t.Fatal("existing account was modified")
	}
	unchanged, err := st.GetUserByID(ctx, viewer.ID)
	if err != nil || unchanged.Role != store.RoleViewer || unchanged.PasswordHash != nil {
		t.Fatalf("existing user=%+v err=%v", unchanged, err)
	}
	const workers = 2
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.RecoverAdmin(ctx, "recovery@example.com", "Recovery", hash)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful concurrent recoveries=%d", success)
	}
	recovery, err := st.GetUserByEmail(ctx, "recovery@example.com")
	if err != nil || recovery == nil || recovery.Role != store.RoleAdmin || !auth.VerifyPassword(*recovery.PasswordHash, "recovery-password") {
		t.Fatalf("recovery=%+v err=%v", recovery, err)
	}
	var count int
	err = conn.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action='admin.recover' AND resource_id=$1 AND auth_method='operator'`, recovery.ID).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("audit count=%d err=%v", count, err)
	}
}

func TestLastUsableAdminProtection(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("valid-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	target, err := st.CreateUser(ctx, "usable@example.com", "Usable", &hash, store.RoleAdmin, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateUser(ctx, "unusable@example.com", "Unusable", nil, store.RoleAdmin, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	policy := store.AuthAvailability{LocalEnabled: true}
	if _, err = st.UpdateUser(ctx, target.ID, target.Email, target.Name, store.RoleViewer, policy); !errors.Is(err, store.ErrLastAdmin) {
		t.Fatalf("demote: %v", err)
	}
	if _, err = st.SetUserDisabled(ctx, target.ID, true, policy); !errors.Is(err, store.ErrLastAdmin) {
		t.Fatalf("disable: %v", err)
	}
	if _, err = st.DeleteUser(ctx, target.ID, policy); !errors.Is(err, store.ErrLastAdmin) {
		t.Fatalf("delete: %v", err)
	}
	if err = st.SetUserPassword(ctx, target.ID, "invalid-hash"); err == nil {
		t.Fatal("invalid password hash accepted")
	}
	if _, err = st.CreateUser(ctx, "other@example.com", "Other", &hash, store.RoleAdmin, store.AuthProviderLocal, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = st.UpdateUser(ctx, target.ID, target.Email, target.Name, store.RoleViewer, policy); err != nil {
		t.Fatalf("demote with usable alternative: %v", err)
	}
}

func TestLocalRecoveryAvailabilityDistinguishesAdministrators(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("viewer-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateUser(ctx, "viewer@example.com", "Viewer", &hash, store.RoleViewer, store.AuthProviderLocal, nil); err != nil {
		t.Fatal(err)
	}
	usable, err := st.HasUsableLocalLogin(ctx)
	if err != nil || !usable {
		t.Fatalf("local=%v err=%v", usable, err)
	}
	admin, err := st.HasUsableLocalAdminLogin(ctx)
	if err != nil || admin {
		t.Fatalf("local admin=%v err=%v", admin, err)
	}
	invalid := "not-a-bcrypt-hash"
	if _, err = st.CreateUser(ctx, "admin@example.com", "Admin", &invalid, store.RoleAdmin, store.AuthProviderLocal, nil); err != nil {
		t.Fatal(err)
	}
	admin, err = st.HasUsableLocalAdminLogin(ctx)
	if err != nil || admin {
		t.Fatalf("invalid hash counted: admin=%v err=%v", admin, err)
	}
}

func TestConcurrentAdminDemotionsPreserveUsableMethod(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("admin-password")
	if err != nil {
		t.Fatal(err)
	}
	var admins []*store.User
	for _, email := range []string{"first@example.com", "second@example.com"} {
		user, err := st.CreateUser(ctx, email, "Admin", &hash, store.RoleAdmin, store.AuthProviderLocal, nil)
		if err != nil {
			t.Fatal(err)
		}
		admins = append(admins, user)
	}
	policy := store.AuthAvailability{LocalEnabled: true}
	errs := make(chan error, len(admins))
	var wg sync.WaitGroup
	for _, user := range admins {
		wg.Add(1)
		go func(user *store.User) {
			defer wg.Done()
			_, err := st.UpdateUser(ctx, user.ID, user.Email, user.Name, store.RoleViewer, policy)
			errs <- err
		}(user)
	}
	wg.Wait()
	close(errs)
	success, refused := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, store.ErrLastAdmin):
			refused++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || refused != 1 {
		t.Fatalf("success=%d refused=%d", success, refused)
	}
}

func TestUnlinkDoesNotCountLockedLocalLogin(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("admin-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateUser(ctx, "locked@example.com", "Locked", &hash, store.RoleAdmin, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: user.ID, ProviderID: "example", Issuer: "https://idp.example", Subject: "subject"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := st.CreateSession(ctx, user.ID, "locked-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = st.GrantOIDCReauthentication(ctx, user.ID, session.ID, identity.ID, store.ReauthIdentityUnlink, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = st.RecordFailedLogin(ctx, user.ID, 1, time.Hour); err != nil {
		t.Fatal(err)
	}
	err = st.UnlinkIdentity(ctx, user.ID, identity.ID, []string{"https://idp.example"}, true, user, session.ID, &session.ID)
	if !errors.Is(err, store.ErrLastAuthenticationMethod) {
		t.Fatalf("locked local login counted as usable: %v", err)
	}
}

func TestRecoverAdminRollsBackWhenAuditFails(t *testing.T) {
	ctx := context.Background()
	st, conn := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("recovery-password")
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `CREATE FUNCTION reject_recovery_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test audit failure'; END $$`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `CREATE TRIGGER reject_recovery_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION reject_recovery_audit()`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.RecoverAdmin(ctx, "recovery@example.com", "Recovery", hash); err == nil {
		t.Fatal("recovery succeeded without an audit event")
	}
	user, err := st.GetUserByEmail(ctx, "recovery@example.com")
	if err != nil || user != nil {
		t.Fatalf("recovery was not rolled back: user=%+v err=%v", user, err)
	}
}

func TestBootstrapRejectsInvalidPasswordHash(t *testing.T) {
	st, _ := isolatedRecoveryStore(t)
	cfg := &config.Config{LocalLoginEnabled: true, BootstrapAdmin: config.BootstrapAdminConfig{Email: "admin@example.com", Name: "Admin", PasswordHash: "invalid"}}
	if err := store.BootstrapAdmin(context.Background(), st, cfg); err == nil {
		t.Fatal("invalid bootstrap bcrypt hash accepted")
	}
	count, err := st.CountUsers(context.Background())
	if err != nil || count != 0 {
		t.Fatalf("count=%d err=%v", count, err)
	}
}
