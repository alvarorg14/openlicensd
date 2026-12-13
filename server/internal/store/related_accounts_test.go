package store_test

import (
	"context"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/store"
)

func TestRelatedAccountsAreInformational(t *testing.T) {
	ctx := context.Background()
	st, _ := isolatedRecoveryStore(t)
	target, err := st.ProvisionOIDCUser(ctx, nil, "Target", store.RoleViewer, store.UserIdentity{ProviderID: "first", Issuer: "https://first.example", Subject: "first", Email: ptrString("Person@Example.com")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateUser(ctx, "person@example.com", "Other", nil, store.RoleOperator, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	third, err := st.ProvisionOIDCUser(ctx, nil, "Third", store.RoleViewer, store.UserIdentity{ProviderID: "second", Issuer: "https://second.example", Subject: "second", Email: ptrString("PERSON@example.com")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := st.CreateUser(ctx, "unrelated@example.com", "Unrelated", nil, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	matches, err := st.ListRelatedAccounts(ctx, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, match := range matches {
		ids[match.ID.String()] = true
	}
	if len(matches) != 2 || !ids[other.ID.String()] || !ids[third.ID.String()] || ids[unrelated.ID.String()] {
		t.Fatalf("matches=%+v", matches)
	}
	saved, err := st.GetUserByID(ctx, other.ID)
	if err != nil || saved == nil || saved.Role != store.RoleOperator {
		t.Fatalf("account changed: %+v %v", saved, err)
	}
}

func ptrString(value string) *string { return &value }

// createUserWithIdentity uses the production provisioning path without fabricating claim verification.
func createUserWithIdentity(ctx context.Context, st *store.Store, email, name string, role store.Role, issuer, subject string) (*store.User, error) {
	return st.ProvisionOIDCUser(ctx, &email, name, role, store.UserIdentity{ProviderID: "test", Issuer: issuer, Subject: subject}, nil)
}
