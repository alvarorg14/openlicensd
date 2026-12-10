package store_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
)

func TestUnlinkProtectsUsableMethodsAndRevokesSessions(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	suffix := uuid.NewString()
	user, err := createUserWithIdentity(ctx, st, "unlink-"+suffix+"@example.com", "OIDC", store.RoleViewer, "https://one.example", suffix)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, "https://one.example", suffix)
	if err != nil {
		t.Fatal(err)
	}
	session, err := st.CreateOIDCSession(ctx, user.ID, "session-"+suffix, "one", identity.ID, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = st.GrantOIDCReauthentication(ctx, user.ID, session.ID, identity.ID, store.ReauthIdentityUnlink, time.Now()); err != nil {
		t.Fatal(err)
	}
	err = st.UnlinkIdentity(ctx, user.ID, identity.ID, []string{"https://one.example"}, false, user, session.ID, &session.ID)
	if !errors.Is(err, store.ErrLastAuthenticationMethod) {
		t.Fatalf("last method: %v", err)
	}
	second, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: user.ID, ProviderID: "two", Issuer: "https://two.example", Subject: "two-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	err = st.UnlinkIdentity(ctx, user.ID, identity.ID, []string{"https://one.example"}, false, user, session.ID, &session.ID)
	if !errors.Is(err, store.ErrLastAuthenticationMethod) {
		t.Fatalf("disabled provider counted: %v", err)
	}
	err = st.UnlinkIdentity(ctx, user.ID, identity.ID, []string{"https://one.example", "https://two.example"}, false, user, session.ID, &session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetSessionByTokenHash(ctx, "session-"+suffix); err != nil || got != nil {
		t.Fatalf("session not revoked: %+v %v", got, err)
	}
	if got, err := st.GetUserByID(ctx, user.ID); err != nil || got == nil {
		t.Fatalf("user removed: %+v %v", got, err)
	}
	if got, err := st.GetIdentityByID(ctx, second.ID); err != nil || got == nil {
		t.Fatalf("other identity removed: %+v %v", got, err)
	}
}
func TestConcurrentUnlinksCannotRemoveAllMethods(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	suffix := uuid.NewString()
	user, err := createUserWithIdentity(ctx, st, "parallel-"+suffix+"@example.com", "OIDC", store.RoleViewer, "https://one.example", suffix)
	if err != nil {
		t.Fatal(err)
	}
	one, err := st.GetIdentityByIssuerAndSubject(ctx, "https://one.example", suffix)
	if err != nil {
		t.Fatal(err)
	}
	two, err := st.CreateUserIdentity(ctx, store.UserIdentity{UserID: user.ID, ProviderID: "two", Issuer: "https://two.example", Subject: "two-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	session, err := st.CreateOIDCSession(ctx, user.ID, "parallel-session-"+suffix, "one", one.ID, nil, nil, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = st.GrantOIDCReauthentication(ctx, user.ID, session.ID, one.ID, store.ReauthIdentityUnlink, time.Now()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, id := range []uuid.UUID{one.ID, two.ID} {
		wg.Add(1)
		go func(id uuid.UUID) {
			defer wg.Done()
			errs <- st.UnlinkIdentity(ctx, user.ID, id, []string{"https://one.example", "https://two.example"}, false, user, session.ID, &session.ID)
		}(id)
	}
	wg.Wait()
	close(errs)
	success, blocked := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, store.ErrLastAuthenticationMethod), errors.Is(err, store.ErrRecentAuthenticationRequired):
			blocked++
		default:
			t.Fatalf("unlink: %v", err)
		}
	}
	if success != 1 || blocked != 1 {
		t.Fatalf("success=%d blocked=%d", success, blocked)
	}
}
