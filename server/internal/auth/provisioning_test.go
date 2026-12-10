package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
)

func TestEntraProvisioningAndConflicts(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tenant := "00000000-0000-4000-8000-000000000001"
	object := uuid.NewString()
	issuer := "https://login.microsoftonline.com/" + tenant + "/v2.0"
	p := oidc.Policy{Type: "entra", IdentityPolicy: "trusted_issuer", EmailAuthority: "none", Issuer: issuer, TenantID: tenant}
	cfg := config.OIDCConfig{DefaultRole: "viewer", AutoProvision: true, AdminObjectIDs: []string{object}}
	claims := &oidc.Claims{Issuer: issuer, Subject: uuid.NewString(), Name: "Entra user", TenantID: tenant, ObjectID: object}
	if err = p.Validate(claims); err != nil {
		t.Fatal(err)
	}
	user, err := auth.ResolveOIDCUser(ctx, st, cfg, p, claims)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, user.ID) //nolint:errcheck
	if user.Email != "" || user.Role != store.RoleAdmin {
		t.Fatalf("unexpected user: %+v", user)
	}
	claims.Email = "observed-" + uuid.NewString() + "@example.com"
	again, err := auth.ResolveOIDCUser(ctx, st, cfg, p, claims)
	if err != nil || again.ID != user.ID || again.Email != "" {
		t.Fatalf("repeat: %+v, %v", again, err)
	}
	localEmail := "local-" + uuid.NewString() + "@example.com"
	hash := "hash"
	local, err := st.CreateUser(ctx, localEmail, "Local", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, local.ID) //nolint:errcheck
	collision := *claims
	collision.Subject = uuid.NewString()
	collision.Email = localEmail
	if _, err = auth.ResolveOIDCUser(ctx, st, cfg, p, &collision); err == nil {
		t.Fatal("untrusted email claimed local account")
	}
	viewerClaims := *claims
	viewerClaims.Subject = uuid.NewString()
	viewerClaims.ObjectID = uuid.NewString()
	viewerClaims.Email = ""
	viewer, err := auth.ResolveOIDCUser(ctx, st, cfg, p, &viewerClaims)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, viewer.ID) //nolint:errcheck
	if _, err = st.SetUserDisabled(ctx, viewer.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = auth.ResolveOIDCUser(ctx, st, cfg, p, &viewerClaims); err == nil {
		t.Fatal("disabled user authenticated")
	}
}

func TestConcurrentOIDCProvisioning(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tenant := uuid.NewString()
	issuer := "https://login.microsoftonline.com/" + tenant + "/v2.0"
	p := oidc.Policy{Type: "entra", IdentityPolicy: "trusted_issuer", EmailAuthority: "none", Issuer: issuer, TenantID: tenant}
	cfg := config.OIDCConfig{DefaultRole: "viewer", AutoProvision: true}
	claims := &oidc.Claims{Issuer: issuer, Subject: uuid.NewString(), Name: "Concurrent", TenantID: tenant, ObjectID: uuid.NewString()}
	type result struct {
		user *auth.ResolvedOIDCUser
		err  error
	}
	results := make(chan result, 8)
	for range 8 {
		go func() { u, e := auth.ResolveOIDCUser(ctx, st, cfg, p, claims); results <- result{u, e} }()
	}
	var id uuid.UUID
	for range 8 {
		r := <-results
		if r.err != nil || r.user == nil {
			t.Fatalf("provision: %v", r.err)
		}
		if id == uuid.Nil {
			id = r.user.ID
		} else if id != r.user.ID {
			t.Fatalf("multiple accounts: %s and %s", id, r.user.ID)
		}
	}
	defer st.DeleteUser(ctx, id) //nolint:errcheck
}

func TestAutomaticLinkRequiresAuthority(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	email := "link-" + uuid.NewString() + "@example.com"
	hash := "hash"
	local, err := st.CreateUser(ctx, email, "Local", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, local.ID) //nolint:errcheck
	verified := true
	claims := &oidc.Claims{Issuer: "https://idp.example", Subject: uuid.NewString(), Name: "Identity", Email: email, EmailVerified: &verified}
	p := oidc.Policy{Issuer: claims.Issuer, IdentityPolicy: "verified_email", EmailAuthority: "none"}
	cfg := config.OIDCConfig{DefaultRole: "viewer", AutoLinkByEmail: true, AdminSubjects: []string{claims.Subject}}
	if _, err = auth.ResolveOIDCUser(ctx, st, cfg, p, claims); err == nil {
		t.Fatal("linked without authority")
	}
	p.EmailAuthority = "provider_verified"
	user, err := auth.ResolveOIDCUser(ctx, st, cfg, p, claims)
	if err != nil {
		t.Fatal(err)
	}
	if user.ID != local.ID || user.Role != store.RoleViewer {
		t.Fatalf("link changed account: %+v", user)
	}
	other := *claims
	other.Subject = uuid.NewString()
	if _, err = auth.ResolveOIDCUser(ctx, st, cfg, p, &other); err == nil {
		t.Fatal("linked a second identity automatically")
	}
}

func TestSubjectAdminAndProvisioningDisabled(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tenant := uuid.NewString()
	issuer := "https://login.microsoftonline.com/" + tenant + "/v2.0"
	p := oidc.Policy{Type: "entra", IdentityPolicy: "trusted_issuer", EmailAuthority: "none", Issuer: issuer, TenantID: tenant}
	claims := &oidc.Claims{Issuer: issuer, Subject: uuid.NewString(), Name: "Admin", TenantID: tenant, ObjectID: uuid.NewString()}
	cfg := config.OIDCConfig{DefaultRole: "viewer", AdminSubjects: []string{claims.Subject}}
	if _, err = auth.ResolveOIDCUser(ctx, st, cfg, p, claims); err == nil {
		t.Fatal("provisioning disabled")
	}
	cfg.AutoProvision = true
	user, err := auth.ResolveOIDCUser(ctx, st, cfg, p, claims)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, user.ID) //nolint:errcheck
	if user.Role != store.RoleAdmin {
		t.Fatalf("role=%s", user.Role)
	}
	cfg.AutoProvision = false
	again, err := auth.ResolveOIDCUser(ctx, st, cfg, p, claims)
	if err != nil || again.ID != user.ID {
		t.Fatalf("existing identity: %+v %v", again, err)
	}
}

func TestGoogleAuthorityAndExistingRoles(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	verified := true
	suffix := uuid.NewString()
	email := "admin-" + suffix + "@gmail.com"
	p := oidc.Policy{Type: "google", IdentityPolicy: "verified_email", EmailAuthority: "google", Issuer: "https://accounts.google.com"}
	cfg := config.OIDCConfig{DefaultRole: "viewer", AutoProvision: true, AdminEmails: []string{email, "external-" + suffix + "@example.com"}}
	claims := &oidc.Claims{Issuer: p.Issuer, Subject: uuid.NewString(), Name: "Google admin", Email: email, EmailVerified: &verified}
	if err = p.Validate(claims); err != nil {
		t.Fatal(err)
	}
	user, err := auth.ResolveOIDCUser(ctx, st, cfg, p, claims)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, user.ID) //nolint:errcheck
	if user.Role != store.RoleAdmin || user.Email != email {
		t.Fatalf("google admin: %+v", user)
	}
	originalSubject := claims.Subject
	claims.Email = "external-" + suffix + "@example.com"
	claims.Subject = uuid.NewString()
	external, err := auth.ResolveOIDCUser(ctx, st, cfg, p, claims)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, external.ID) //nolint:errcheck
	if external.Role != store.RoleViewer || external.Email != "" {
		t.Fatalf("non-authoritative user: %+v", external)
	}
	cfg.AdminEmails = nil
	claims.Subject = originalSubject
	again, err := auth.ResolveOIDCUser(ctx, st, cfg, p, claims)
	if err != nil || again.Role != store.RoleAdmin || again.Email != email {
		t.Fatalf("existing role/email: %+v %v", again, err)
	}
}

func TestOIDCProfilePreservesAccountNameAndPicture(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	verified := true
	suffix := uuid.NewString()
	claims := &oidc.Claims{Issuer: "https://profile.example", Subject: suffix, Name: "Original name", Email: suffix + "@example.com", EmailVerified: &verified, Picture: "https://images.example/first"}
	policy := oidc.Policy{Issuer: claims.Issuer, IdentityPolicy: "verified_email", EmailAuthority: "provider_verified"}
	cfg := config.OIDCConfig{ID: "profile", AutoProvision: true, DefaultRole: "viewer"}
	user, err := auth.ResolveOIDCUser(ctx, st, cfg, policy, claims)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, user.ID) //nolint:errcheck
	claims.Name = "Different provider name"
	claims.Picture = "https://images.example/second"
	claims.Email = "changed-" + suffix + "@example.com"
	repeated, err := auth.ResolveOIDCUser(ctx, st, cfg, policy, claims)
	if err != nil {
		t.Fatal(err)
	}
	if repeated.Name != "Original name" || repeated.PictureURL == nil || *repeated.PictureURL != "https://images.example/first" || repeated.Email != suffix+"@example.com" {
		t.Fatalf("account profile changed: %+v", repeated)
	}
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, claims.Issuer, claims.Subject)
	if err != nil || identity == nil || identity.Email == nil || *identity.Email != claims.Email {
		t.Fatalf("identity=%+v err=%v", identity, err)
	}
}

func TestConcurrentAutomaticEmailLinking(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	suffix := uuid.NewString()
	email := suffix + "@example.com"
	hash := "local-hash"
	local, err := st.CreateUser(ctx, email, "Local", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteUser(ctx, local.ID) //nolint:errcheck
	verified := true
	claims := &oidc.Claims{Issuer: "https://idp.example", Subject: suffix, Name: "Identity", Email: email, EmailVerified: &verified}
	policy := oidc.Policy{Issuer: claims.Issuer, IdentityPolicy: "verified_email", EmailAuthority: "provider_verified"}
	cfg := config.OIDCConfig{ID: "idp", AutoLinkByEmail: true, DefaultRole: "admin"}
	type outcome struct {
		user *auth.ResolvedOIDCUser
		err  error
	}
	results := make(chan outcome, 8)
	for range 8 {
		go func() { user, err := auth.ResolveOIDCUser(ctx, st, cfg, policy, claims); results <- outcome{user, err} }()
	}
	for range 8 {
		result := <-results
		if result.err != nil || result.user == nil || result.user.ID != local.ID || result.user.Role != store.RoleViewer {
			t.Fatalf("link outcome=%+v err=%v", result.user, result.err)
		}
	}
	identities, err := st.ListUserIdentities(ctx, local.ID)
	if err != nil || len(identities) != 1 {
		t.Fatalf("identities=%+v err=%v", identities, err)
	}
}

func TestConcurrentProvisioningSameEmailDoesNotMergeIdentities(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	suffix := uuid.NewString()
	email := suffix + "@example.com"
	verified := true
	policy := oidc.Policy{Issuer: "https://idp.example", IdentityPolicy: "verified_email", EmailAuthority: "provider_verified"}
	cfg := config.OIDCConfig{ID: "idp", AutoProvision: true, DefaultRole: "viewer"}
	type outcome struct {
		user *auth.ResolvedOIDCUser
		err  error
	}
	results := make(chan outcome, 2)
	for _, subject := range []string{"first-" + suffix, "second-" + suffix} {
		go func(subject string) {
			claims := &oidc.Claims{Issuer: policy.Issuer, Subject: subject, Name: "New", Email: email, EmailVerified: &verified}
			user, err := auth.ResolveOIDCUser(ctx, st, cfg, policy, claims)
			results <- outcome{user, err}
		}(subject)
	}
	var user *auth.ResolvedOIDCUser
	var denied int
	for range 2 {
		result := <-results
		if result.err == nil {
			if user != nil {
				t.Fatal("both unrelated identities provisioned")
			}
			user = result.user
		} else if errors.Is(result.err, auth.ErrAccountLinkRequired) {
			denied++
		} else {
			t.Fatalf("unexpected error: %v", result.err)
		}
	}
	if user == nil || denied != 1 || user.Role != store.RoleViewer {
		t.Fatalf("user=%+v denied=%d", user, denied)
	}
	defer st.DeleteUser(ctx, user.ID) //nolint:errcheck
	identities, err := st.ListUserIdentities(ctx, user.ID)
	if err != nil || len(identities) != 1 {
		t.Fatalf("identities=%+v err=%v", identities, err)
	}
}
