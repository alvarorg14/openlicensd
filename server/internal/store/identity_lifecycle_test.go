package store_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
)

func TestDetachedIdentityIsReservedUntilExplicitRelink(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateUser(ctx, "owner@example.com", "Owner", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	local, err := st.CreateSession(ctx, user.ID, "local-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	original := store.UserIdentity{UserID: user.ID, ProviderID: "example", Issuer: "https://idp.example", Subject: "stable-subject"}
	identity, err := st.CreateUserIdentity(ctx, original)
	if err != nil {
		t.Fatal(err)
	}
	oidcSession, err := st.CreateOIDCSession(ctx, user.ID, "oidc-session", "example", identity.ID, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = st.GrantLocalReauthentication(ctx, user.ID, local.ID, store.ReauthIdentityUnlink, hash); err != nil {
		t.Fatal(err)
	}
	if err = st.UnlinkIdentity(ctx, user.ID, identity.ID, []string{original.Issuer}, true, user, local.ID, &local.ID); err != nil {
		t.Fatal(err)
	}
	detached, err := st.GetIdentityByIssuerAndSubject(ctx, original.Issuer, original.Subject)
	if err != nil || detached == nil || detached.State != store.IdentityDetached || detached.UserID != user.ID {
		t.Fatalf("detached=%+v err=%v", detached, err)
	}
	if session, err := st.GetSessionByTokenHash(ctx, oidcSession.TokenHash); err != nil || session != nil {
		t.Fatalf("OIDC session=%+v err=%v", session, err)
	}
	if _, err = st.CreateOIDCSession(ctx, user.ID, "after-unlink", "example", identity.ID, nil, nil, time.Now().Add(time.Hour)); !errors.Is(err, store.ErrIdentityInactive) {
		t.Fatalf("session created after unlink: %v", err)
	}
	claims := &oidc.Claims{Issuer: original.Issuer, Subject: original.Subject, Name: "New"}
	cfg := config.OIDCConfig{AutoProvision: true, DefaultRole: "admin", AdminSubjects: []string{original.Subject}}
	if _, err = auth.ResolveOIDCUser(ctx, st, cfg, oidc.Policy{}, claims); !errors.Is(err, store.ErrIdentityInactive) {
		t.Fatalf("detached login: %v", err)
	}
	if _, err = st.ProvisionOIDCUser(ctx, nil, "new", store.RoleAdmin, original, nil); err == nil {
		t.Fatal("detached identity was reprovisioned")
	}
	other, err := st.CreateUser(ctx, "other@example.com", "Other", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	otherSession, err := st.CreateSession(ctx, other.ID, "other-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = st.GrantLocalReauthentication(ctx, other.ID, otherSession.ID, store.ReauthIdentityLink, hash); err != nil {
		t.Fatal(err)
	}
	if _, err = st.LinkVerifiedIdentity(ctx, other.ID, otherSession.ID, original); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("cross-account relink: %v", err)
	}
	if err = st.GrantLocalReauthentication(ctx, user.ID, local.ID, store.ReauthIdentityLink, hash); err != nil {
		t.Fatal(err)
	}
	relinked, err := st.LinkVerifiedIdentity(ctx, user.ID, local.ID, original)
	if err != nil || relinked == nil || relinked.ID != identity.ID || relinked.State != store.IdentityActive {
		t.Fatalf("relink=%+v err=%v", relinked, err)
	}
}

func TestConcurrentUnlinkAndSessionCreation(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateUser(ctx, "race@example.com", "Race", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	local, err := st.CreateSession(ctx, user.ID, "race-local", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: user.ID, ProviderID: "example", Issuer: "https://idp.example", Subject: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.GrantLocalReauthentication(ctx, user.ID, local.ID, store.ReauthIdentityUnlink, hash); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	errs := make(chan error, 2)
	go func() {
		defer wg.Done()
		_, err := st.CreateOIDCSession(ctx, user.ID, "race-oidc", "example", identity.ID, nil, nil, time.Now().Add(time.Hour))
		if errors.Is(err, store.ErrIdentityInactive) {
			err = nil
		}
		errs <- err
	}()
	go func() {
		defer wg.Done()
		errs <- st.UnlinkIdentity(ctx, user.ID, identity.ID, []string{identity.Issuer}, true, user, local.ID, &local.ID)
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if session, err := st.GetSessionByTokenHash(ctx, "race-oidc"); err != nil || session != nil {
		t.Fatalf("detached identity left usable session: %+v %v", session, err)
	}
}

func TestConcurrentAdminRevocationAndSessionCreation(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := st.CreateUser(ctx, "admin-race@example.com", "Admin", &hash, store.RoleAdmin, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	target, err := st.CreateUser(ctx, "target-race@example.com", "Target", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	adminSession, err := st.CreateSession(ctx, admin.ID, "admin-race-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: target.ID, ProviderID: "example", Issuer: "https://idp.example", Subject: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.GrantLocalReauthentication(ctx, admin.ID, adminSession.ID, store.ReauthIdentityAdmin, hash); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	go func() {
		<-start
		_, err := st.CreateOIDCSession(ctx, target.ID, "revocation-race-oidc", "example", identity.ID, nil, nil, time.Now().Add(time.Hour))
		if errors.Is(err, store.ErrIdentityInactive) {
			err = nil
		}
		errs <- err
	}()
	go func() {
		<-start
		errs <- st.AdminIdentityTransition(ctx, identity.ID, admin.ID, adminSession.ID, "revoke", store.AuthAvailability{LocalEnabled: true})
	}()
	close(start)
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if t.Failed() {
		return
	}
	revoked, err := st.GetIdentityByID(ctx, identity.ID)
	if err != nil || revoked == nil || revoked.State != store.IdentityRevoked {
		t.Fatalf("identity not revoked: %+v %v", revoked, err)
	}
	if session, err := st.GetSessionByTokenHash(ctx, "revocation-race-oidc"); err != nil || session != nil {
		t.Fatalf("revoked identity left usable session: %+v %v", session, err)
	}
}

func TestRevokedIdentitySurvivesStoreRestartAndAliasChange(t *testing.T) {
	ctx := context.Background()
	st, conn := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := st.CreateUser(ctx, "restart-admin@example.com", "Admin", &hash, store.RoleAdmin, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	target, err := st.CreateUser(ctx, "restart-target@example.com", "Target", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	adminSession, err := st.CreateSession(ctx, admin.ID, "restart-admin-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: target.ID, ProviderID: "old-alias", Issuer: "https://idp.example", Subject: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateOIDCSession(ctx, target.ID, "restart-oidc-session", "old-alias", identity.ID, nil, nil, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = st.GrantLocalReauthentication(ctx, admin.ID, adminSession.ID, store.ReauthIdentityAdmin, hash); err != nil {
		t.Fatal(err)
	}
	if err = st.AdminIdentityTransition(ctx, identity.ID, admin.ID, adminSession.ID, "revoke", store.AuthAvailability{LocalEnabled: true}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	reopened, err := store.New(ctx, conn.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	stored, err := reopened.GetIdentityByIssuerAndSubject(ctx, identity.Issuer, identity.Subject)
	if err != nil || stored == nil || stored.ID != identity.ID || stored.State != store.IdentityRevoked {
		t.Fatalf("revocation after restart: identity=%+v err=%v", stored, err)
	}
	if session, err := reopened.GetSessionByTokenHash(ctx, "restart-oidc-session"); err != nil || session != nil {
		t.Fatalf("revoked session after restart: %+v %v", session, err)
	}
	claims := &oidc.Claims{Issuer: identity.Issuer, Subject: identity.Subject, Name: "Blocked"}
	provider := config.OIDCConfig{ID: "new-alias", AutoProvision: true, DefaultRole: "admin", AdminSubjects: []string{identity.Subject}}
	if _, err = auth.ResolveOIDCUser(ctx, reopened, provider, oidc.Policy{}, claims); !errors.Is(err, store.ErrIdentityInactive) {
		t.Fatalf("revoked identity accepted after restart and alias change: %v", err)
	}
}

func TestDeletedUserLeavesRevokedIdentityReservation(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	user, err := createUserWithIdentity(ctx, st, "deleted@example.com", "Deleted", store.RoleViewer, "https://idp.example", "deleted-subject")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := st.DeleteUser(ctx, user.ID); err != nil || !ok {
		t.Fatalf("delete=%v err=%v", ok, err)
	}
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, "https://idp.example", "deleted-subject")
	if err != nil || identity == nil || identity.State != store.IdentityRevoked || identity.UserID != uuid.Nil {
		t.Fatalf("identity=%+v err=%v", identity, err)
	}
	if _, err = createUserWithIdentity(ctx, st, "replacement@example.com", "Replacement", store.RoleAdmin, "https://idp.example", "deleted-subject"); err == nil {
		t.Fatal("deleted user's identity was reprovisioned")
	}
}

func TestSessionAbsoluteLifetimeAndRevocation(t *testing.T) {
	ctx := context.Background()
	st, conn := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateUser(ctx, "lifetime@example.com", "Lifetime", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	session, err := st.CreateSession(ctx, user.ID, "lifetime-session", store.AuthProviderLocal, nil, nil, time.Now().Add(24*time.Hour), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if session.ExpiresAt.After(session.AbsoluteExpiresAt) || session.AbsoluteExpiresAt.After(time.Now().Add(61*time.Minute)) {
		t.Fatalf("session deadlines=%+v", session)
	}
	if err = st.TouchSession(ctx, session.ID, time.Now().Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	touched, err := st.GetSessionByTokenHash(ctx, "lifetime-session")
	if err != nil || touched == nil || touched.ExpiresAt.After(touched.AbsoluteExpiresAt) {
		t.Fatalf("renewed=%+v err=%v", touched, err)
	}
	if _, err = conn.Exec(ctx, `UPDATE sessions SET absolute_expires_at=NOW()-interval '1 second',expires_at=NOW()+interval '1 hour' WHERE id=$1`, session.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetSessionByTokenHash(ctx, "lifetime-session"); err != nil || got != nil {
		t.Fatalf("expired session=%+v err=%v", got, err)
	}
	if err = st.TouchSession(ctx, session.ID, time.Now().Add(time.Hour)); err == nil {
		t.Fatal("absolute-expired session was renewed")
	}
	second, err := st.CreateSession(ctx, user.ID, "revoked-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = st.RevokeSession(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if err = st.TouchSession(ctx, second.ID, time.Now().Add(time.Hour)); err == nil {
		t.Fatal("revoked session was renewed")
	}
}

func TestAdminIdentityRevocationRestoreAndRelease(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := st.CreateUser(ctx, "admin@example.com", "Admin", &hash, store.RoleAdmin, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	target, err := st.CreateUser(ctx, "target@example.com", "Target", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	adminSession, err := st.CreateSession(ctx, admin.ID, "admin-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	targetSession, err := st.CreateSession(ctx, target.ID, "target-local", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: target.ID, ProviderID: "old-alias", Issuer: "https://idp.example", Subject: "subject"})
	if err != nil {
		t.Fatal(err)
	}
	oidcSession, err := st.CreateOIDCSession(ctx, target.ID, "target-oidc", "old-alias", identity.ID, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = st.GrantOIDCReauthentication(ctx, target.ID, targetSession.ID, identity.ID, store.ReauthIdentityLink, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = st.GrantOIDCReauthentication(ctx, target.ID, targetSession.ID, identity.ID, store.ReauthIdentityLink, time.Now().Add(-6*time.Minute)); !errors.Is(err, store.ErrRecentAuthenticationRequired) {
		t.Fatalf("stale provider authentication accepted: %v", err)
	}
	grant := func() {
		t.Helper()
		if err := st.GrantLocalReauthentication(ctx, admin.ID, adminSession.ID, store.ReauthIdentityAdmin, hash); err != nil {
			t.Fatal(err)
		}
	}
	if err = st.AdminIdentityTransition(ctx, identity.ID, admin.ID, adminSession.ID, "revoke", store.AuthAvailability{LocalEnabled: true}); !errors.Is(err, store.ErrRecentAuthenticationRequired) {
		t.Fatalf("revocation without proof: %v", err)
	}
	grant()
	if err = st.AdminIdentityTransition(ctx, identity.ID, admin.ID, adminSession.ID, "revoke", store.AuthAvailability{LocalEnabled: true}); err != nil {
		t.Fatal(err)
	}
	revoked, err := st.GetIdentityByIssuerAndSubject(ctx, identity.Issuer, identity.Subject)
	if err != nil || revoked.State != store.IdentityRevoked {
		t.Fatalf("revoked=%+v err=%v", revoked, err)
	}
	if got, err := st.GetSessionByTokenHash(ctx, oidcSession.TokenHash); err != nil || got != nil {
		t.Fatalf("revoked session=%+v err=%v", got, err)
	}
	if got, err := st.GetSessionByTokenHash(ctx, targetSession.TokenHash); err != nil || got == nil {
		t.Fatalf("unrelated local session=%+v err=%v", got, err)
	}
	if fresh, err := st.RecentSession(ctx, target.ID, targetSession.ID, store.ReauthIdentityLink); err != nil || fresh {
		t.Fatalf("revoked identity left a usable reauthentication proof: %v %v", fresh, err)
	}
	claims := &oidc.Claims{Issuer: identity.Issuer, Subject: identity.Subject, Name: "Blocked"}
	cfg := config.OIDCConfig{ID: "renamed", AutoProvision: true, AutoLinkByEmail: true, DefaultRole: "admin", AdminSubjects: []string{identity.Subject}, RoleMappingClaim: "roles", RoleMapping: map[string]string{"admin": "admin"}}
	if _, err = auth.ResolveOIDCUser(ctx, st, cfg, oidc.Policy{}, claims); !errors.Is(err, store.ErrIdentityInactive) {
		t.Fatalf("revoked login: %v", err)
	}
	if err = st.GrantLocalReauthentication(ctx, target.ID, targetSession.ID, store.ReauthIdentityLink, hash); err != nil {
		t.Fatal(err)
	}
	if _, err = st.LinkVerifiedIdentity(ctx, target.ID, targetSession.ID, *identity); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("revoked identity relink: %v", err)
	}
	grant()
	if err = st.AdminIdentityTransition(ctx, identity.ID, admin.ID, adminSession.ID, "restore", store.AuthAvailability{LocalEnabled: true}); err != nil {
		t.Fatal(err)
	}
	restored, err := st.GetIdentityByID(ctx, identity.ID)
	if err != nil || restored.State != store.IdentityActive || restored.UserID != target.ID {
		t.Fatalf("restored=%+v err=%v", restored, err)
	}
	grant()
	if err = st.AdminIdentityTransition(ctx, identity.ID, admin.ID, adminSession.ID, "release", store.AuthAvailability{LocalEnabled: true}); !errors.Is(err, store.ErrInvalidIdentityTransition) {
		t.Fatalf("release active identity: %v", err)
	}
	if err = st.GrantLocalReauthentication(ctx, target.ID, targetSession.ID, store.ReauthIdentityUnlink, hash); err != nil {
		t.Fatal(err)
	}
	if err = st.UnlinkIdentity(ctx, target.ID, identity.ID, []string{identity.Issuer}, true, target, targetSession.ID, &targetSession.ID); err != nil {
		t.Fatal(err)
	}
	grant()
	if err = st.AdminIdentityTransition(ctx, identity.ID, admin.ID, adminSession.ID, "release", store.AuthAvailability{LocalEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if existing, err := st.GetIdentityByID(ctx, identity.ID); err != nil || existing != nil {
		t.Fatalf("released identity=%+v err=%v", existing, err)
	}
	replacement, err := createUserWithIdentity(ctx, st, "replacement@example.com", "Replacement", store.RoleOperator, identity.Issuer, identity.Subject)
	if err != nil || replacement.ID == target.ID || replacement.Role != store.RoleOperator {
		t.Fatalf("replacement=%+v err=%v", replacement, err)
	}
	unchanged, err := st.GetUserByID(ctx, target.ID)
	if err != nil || unchanged.Role != store.RoleViewer {
		t.Fatalf("original role changed: %+v %v", unchanged, err)
	}
}

func TestProviderDisableRevokesOnlyDisabledIssuerSessions(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateUser(ctx, "providers@example.com", "Providers", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: user.ID, ProviderID: "old-first", Issuer: "https://first.example", Subject: "first"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: user.ID, ProviderID: "old-second", Issuer: "https://second.example", Subject: "second"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		token    string
		identity *store.UserIdentity
	}{{"first-session", first}, {"second-session", second}} {
		if _, err = st.CreateOIDCSession(ctx, user.ID, tc.token, tc.identity.ProviderID, tc.identity.ID, nil, nil, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.CreateSession(ctx, user.ID, "local-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	count, err := st.RevokeSessionsForDisabledOIDCIssuers(ctx, []string{"https://second.example"})
	if err != nil || count != 1 {
		t.Fatalf("revoked=%d err=%v", count, err)
	}
	for token, want := range map[string]bool{"first-session": false, "second-session": true, "local-session": true} {
		session, err := st.GetSessionByTokenHash(ctx, token)
		if err != nil || (session != nil) != want {
			t.Fatalf("%s session=%+v err=%v", token, session, err)
		}
	}
}

func TestReauthenticationProofIsScopedAndExpires(t *testing.T) {
	ctx := context.Background()
	st, conn := isolatedRecoveryStore(t)
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateUser(ctx, "proof@example.com", "Proof", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	session, err := st.CreateSession(ctx, user.ID, "proof-session", store.AuthProviderLocal, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	ok, err := st.RecentSession(ctx, user.ID, session.ID, store.ReauthIdentityLink)
	if err != nil || ok {
		t.Fatalf("new session counted as fresh: %v %v", ok, err)
	}
	if err = st.GrantLocalReauthentication(ctx, user.ID, session.ID, store.ReauthIdentityLink, hash); err != nil {
		t.Fatal(err)
	}
	ok, err = st.RecentSession(ctx, user.ID, session.ID, store.ReauthIdentityUnlink)
	if err != nil || ok {
		t.Fatalf("proof escaped scope: %v %v", ok, err)
	}
	if _, err = conn.Exec(ctx, `UPDATE sessions SET reauthenticated_at=NOW()-interval '6 minutes' WHERE id=$1`, session.ID); err != nil {
		t.Fatal(err)
	}
	ok, err = st.RecentSession(ctx, user.ID, session.ID, store.ReauthIdentityLink)
	if err != nil || ok {
		t.Fatalf("expired proof accepted: %v %v", ok, err)
	}
	if err = st.GrantLocalReauthentication(ctx, user.ID, session.ID, store.ReauthIdentityLink, hash); err != nil {
		t.Fatal(err)
	}
	newHash, err := auth.HashPassword("new-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = st.SetUserPassword(ctx, user.ID, newHash); err != nil {
		t.Fatal(err)
	}
	ok, err = st.RecentSession(ctx, user.ID, session.ID, store.ReauthIdentityLink)
	if err != nil || ok {
		t.Fatalf("password change left proof valid: %v %v", ok, err)
	}
}
