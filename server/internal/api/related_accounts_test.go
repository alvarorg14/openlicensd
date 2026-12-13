package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
)

func TestRelatedAccountsRestrictedToAdministrators(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()
	suffix := uuid.NewString()
	email := suffix + "@example.com"
	target, err := env.Store.ProvisionOIDCUser(ctx, nil, "Target", store.RoleViewer, store.UserIdentity{ProviderID: "example", Issuer: "https://issuer.example", Subject: suffix, Email: &email}, nil)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("viewer-password")
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := env.Store.CreateUser(ctx, email, "Viewer", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/users/" + target.ID.String() + "/related-accounts"
	if response := doJSON(t, env.Handler, http.MethodGet, path, nil, nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status=%d", response.Code)
	}
	viewerCookies := login(t, env.Handler, viewer.Email, "viewer-password")
	if response := doJSON(t, env.Handler, http.MethodGet, path, nil, viewerCookies); response.Code != http.StatusForbidden {
		t.Fatalf("viewer status=%d", response.Code)
	}
	adminCookies := login(t, env.Handler, env.Email, env.Password)
	response := doJSON(t, env.Handler, http.MethodGet, path, nil, adminCookies)
	if response.Code != http.StatusOK {
		t.Fatalf("admin status=%d body=%s", response.Code, response.Body.String())
	}
	var result struct {
		Accounts []store.RelatedAccount `json:"accounts"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || len(result.Accounts) != 1 || result.Accounts[0].ID != viewer.ID {
		t.Fatalf("matches=%+v err=%v", result, err)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache control=%q", response.Header().Get("Cache-Control"))
	}
}

func TestUserListAuthenticationMethods(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()
	suffix := uuid.NewString()
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := env.Store.CreateUser(ctx, suffix+"@example.com", "Summary", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = env.Store.CreateUserIdentity(ctx, store.UserIdentity{UserID: user.ID, ProviderID: "removed", Issuer: "https://removed.example", Subject: suffix})
	if err != nil {
		t.Fatal(err)
	}
	cookies := login(t, env.Handler, env.Email, env.Password)
	response := doJSON(t, env.Handler, http.MethodGet, "/api/v1/users?search="+suffix, nil, cookies)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	var result struct {
		Items []struct {
			ID      uuid.UUID `json:"id"`
			Methods []struct {
				Type      string `json:"type"`
				Available bool   `json:"available"`
			} `json:"authentication_methods"`
		} `json:"items"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != user.ID || len(result.Items[0].Methods) != 2 || result.Items[0].Methods[0].Type != "local" || !result.Items[0].Methods[0].Available || result.Items[0].Methods[1].Type != "oidc" || result.Items[0].Methods[1].Available {
		t.Fatalf("response=%s", response.Body.String())
	}
}

func TestIdentityMetadataAuthorizationAndNullVerification(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()
	suffix := uuid.NewString()
	hash, err := auth.HashPassword("viewer-password")
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := env.Store.CreateUser(ctx, suffix+"@example.com", "Viewer", &hash, store.RoleViewer, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	observed := "observed-" + suffix + "@example.com"
	username := "observed-user"
	_, err = env.Store.CreateUserIdentity(ctx, store.UserIdentity{UserID: viewer.ID, ProviderID: "removed", Issuer: "https://idp.example", Subject: suffix, Email: &observed, PreferredUsername: &username})
	if err != nil {
		t.Fatal(err)
	}
	viewerCookies := login(t, env.Handler, viewer.Email, "viewer-password")
	own := doJSON(t, env.Handler, http.MethodGet, "/api/v1/auth/identities", nil, viewerCookies)
	if own.Code != http.StatusOK {
		t.Fatalf("own status=%d", own.Code)
	}
	var result struct {
		Identities []struct {
			Email         *string `json:"email"`
			EmailVerified *bool   `json:"email_verified"`
			Username      *string `json:"preferred_username"`
			Authority     *string `json:"configured_email_authority"`
		} `json:"identities"`
	}
	if err = json.Unmarshal(own.Body.Bytes(), &result); err != nil || len(result.Identities) != 1 {
		t.Fatalf("body=%s err=%v", own.Body.String(), err)
	}
	item := result.Identities[0]
	if item.Email == nil || *item.Email != observed || item.EmailVerified != nil || item.Username == nil || *item.Username != username || item.Authority != nil {
		t.Fatalf("identity=%+v", item)
	}
	otherPath := "/api/v1/users/" + viewer.ID.String() + "/identities"
	if rec := doJSON(t, env.Handler, http.MethodGet, otherPath, nil, viewerCookies); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer status=%d", rec.Code)
	}
	adminCookies := login(t, env.Handler, env.Email, env.Password)
	if rec := doJSON(t, env.Handler, http.MethodGet, otherPath, nil, adminCookies); rec.Code != http.StatusOK {
		t.Fatalf("admin status=%d", rec.Code)
	}
}
