package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/version"
)

func TestRolePermissions(t *testing.T) {
	env := setupTestEnv(t)
	handler := env.Handler
	adminCookies := login(t, handler, env.Email, env.Password)

	viewerEmail := fmt.Sprintf("viewer-%d@example.com", time.Now().UnixNano())
	createViewer := doJSON(t, handler, http.MethodPost, "/api/v1/users", map[string]any{
		"email":    viewerEmail,
		"name":     "Viewer User",
		"password": "viewer-password",
		"role":     "viewer",
	}, adminCookies)
	if createViewer.Code != http.StatusCreated {
		t.Fatalf("create viewer status=%d body=%s", createViewer.Code, createViewer.Body.String())
	}

	viewerCookies := login(t, handler, viewerEmail, "viewer-password")

	listResp := doJSON(t, handler, http.MethodGet, "/api/v1/licenses", nil, viewerCookies)
	if listResp.Code != http.StatusOK {
		t.Fatalf("viewer list licenses status=%d", listResp.Code)
	}

	productCode := fmt.Sprintf("viewer-license-%d", time.Now().UnixNano())
	createProduct := doJSON(t, handler, http.MethodPost, "/api/v1/products", map[string]any{
		"name": "Viewer License Product",
		"code": productCode,
	}, adminCookies)
	if createProduct.Code != http.StatusCreated {
		t.Fatalf("create product status=%d body=%s", createProduct.Code, createProduct.Body.String())
	}
	var product map[string]any
	if err := json.Unmarshal(createProduct.Body.Bytes(), &product); err != nil {
		t.Fatalf("decode product response: %v", err)
	}
	productID := product["id"].(string)

	createPolicy := doJSON(t, handler, http.MethodPost, "/api/v1/policies", map[string]any{
		"product_id":       productID,
		"name":             "Perpetual",
		"expiration_basis": "on_creation",
	}, adminCookies)
	if createPolicy.Code != http.StatusCreated {
		t.Fatalf("create policy status=%d body=%s", createPolicy.Code, createPolicy.Body.String())
	}
	var policy map[string]any
	if err := json.Unmarshal(createPolicy.Body.Bytes(), &policy); err != nil {
		t.Fatalf("decode policy response: %v", err)
	}
	policyID := policy["id"].(string)

	createLicense := doJSON(t, handler, http.MethodPost, "/api/v1/licenses", map[string]any{
		"label":      "viewer-get-test",
		"product_id": productID,
		"policy_id":  policyID,
	}, adminCookies)
	if createLicense.Code != http.StatusCreated {
		t.Fatalf("create license status=%d body=%s", createLicense.Code, createLicense.Body.String())
	}
	var license map[string]any
	if err := json.Unmarshal(createLicense.Body.Bytes(), &license); err != nil {
		t.Fatalf("decode license response: %v", err)
	}
	licenseID := license["id"].(string)

	getResp := doJSON(t, handler, http.MethodGet, "/api/v1/licenses/"+licenseID, nil, viewerCookies)
	if getResp.Code != http.StatusOK {
		t.Fatalf("viewer get license status=%d body=%s", getResp.Code, getResp.Body.String())
	}

	writeResp := doJSON(t, handler, http.MethodPost, "/api/v1/products", map[string]any{
		"name": "Forbidden Product",
		"code": "forbidden-product",
	}, viewerCookies)
	if writeResp.Code != http.StatusForbidden {
		t.Fatalf("viewer create product status=%d want 403", writeResp.Code)
	}

	usersResp := doJSON(t, handler, http.MethodGet, "/api/v1/users", nil, viewerCookies)
	if usersResp.Code != http.StatusForbidden {
		t.Fatalf("viewer list users status=%d want 403", usersResp.Code)
	}
}

func TestCSRFRequired(t *testing.T) {
	env := setupTestEnv(t)
	handler := env.Handler
	cookies := login(t, handler, env.Email, env.Password)

	sessionOnly := []*http.Cookie{findCookie(cookies, auth.SessionCookieName)}
	resp := doJSON(t, handler, http.MethodPost, "/api/v1/products", map[string]any{
		"name": "CSRF Test",
		"code": "csrf-test",
	}, sessionOnly)
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("missing csrf status=%d want 401", resp.Code)
	}
}

func TestAuthProviders(t *testing.T) {
	env := setupTestEnv(t)

	resp := doJSON(t, env.Handler, http.MethodGet, "/api/v1/auth/providers", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("providers status=%d", resp.Code)
	}
}

func TestLoginRejectsOversizedBody(t *testing.T) {
	env := setupTestEnv(t)
	handler := env.Handler

	largeBody := strings.Repeat("a", 2*1024*1024)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(largeBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized login status=%d want 413 body=%s", rec.Code, rec.Body.String())
	}
}

func TestChangeOwnPassword(t *testing.T) {
	env := setupTestEnv(t)
	handler := env.Handler

	cookies := login(t, handler, env.Email, env.Password)
	otherCookies := login(t, handler, env.Email, env.Password)

	wrongResp := doJSON(t, handler, http.MethodPost, "/api/v1/auth/password", map[string]string{
		"current_password": env.Password,
		"password":         "short",
	}, cookies)
	if wrongResp.Code != http.StatusBadRequest {
		t.Fatalf("short password status=%d want 400 body=%s", wrongResp.Code, wrongResp.Body.String())
	}

	wrongResp = doJSON(t, handler, http.MethodPost, "/api/v1/auth/password", map[string]string{
		"current_password": "wrong-password",
		"password":         "new-password-123",
	}, cookies)
	if wrongResp.Code != http.StatusBadRequest {
		t.Fatalf("wrong current password status=%d want 400 body=%s", wrongResp.Code, wrongResp.Body.String())
	}

	newPassword := "new-password-123"
	changeResp := doJSON(t, handler, http.MethodPost, "/api/v1/auth/password", map[string]string{
		"current_password": env.Password,
		"password":         newPassword,
	}, cookies)
	if changeResp.Code != http.StatusNoContent {
		t.Fatalf("change password status=%d want 204 body=%s", changeResp.Code, changeResp.Body.String())
	}

	meResp := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, cookies)
	if meResp.Code != http.StatusOK {
		t.Fatalf("current session after password change status=%d want 200", meResp.Code)
	}

	otherMeResp := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, otherCookies)
	if otherMeResp.Code != http.StatusUnauthorized {
		t.Fatalf("other session after password change status=%d want 401", otherMeResp.Code)
	}

	oldLoginResp := doJSON(t, handler, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email":    env.Email,
		"password": env.Password,
	}, nil)
	if oldLoginResp.Code != http.StatusUnauthorized {
		t.Fatalf("old password login status=%d want 401", oldLoginResp.Code)
	}

	newCookies := login(t, handler, env.Email, newPassword)
	newMeResp := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, newCookies)
	if newMeResp.Code != http.StatusOK {
		t.Fatalf("new password login status=%d want 200", newMeResp.Code)
	}
}

func TestGetCurrentUserIncludesServerVersion(t *testing.T) {
	env := setupTestEnv(t)
	handler := env.Handler
	cookies := login(t, handler, env.Email, env.Password)

	meResp := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, cookies)
	if meResp.Code != http.StatusOK {
		t.Fatalf("auth/me status=%d want 200 body=%s", meResp.Code, meResp.Body.String())
	}

	var me map[string]any
	if err := json.Unmarshal(meResp.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode auth/me: %v", err)
	}

	for _, key := range []string{"id", "email", "name", "role", "auth_provider", "auth_method", "has_password", "picture_url", "server_version", "session_authentication"} {
		if _, ok := me[key]; !ok {
			t.Fatalf("session auth/me missing %q: %#v", key, me)
		}
	}
	if me["auth_method"] != string(auth.AuthMethodSession) {
		t.Fatalf("auth_method=%v want session", me["auth_method"])
	}
	sessionAuth, ok := me["session_authentication"].(map[string]any)
	if !ok || sessionAuth["type"] != "local" || sessionAuth["provider_id"] != nil || sessionAuth["identity_id"] != nil {
		t.Fatalf("session authentication=%v", me["session_authentication"])
	}
	if _, ok := me["token_id"]; ok {
		t.Fatalf("session auth/me must not include token_id: %#v", me["token_id"])
	}

	got, ok := me["server_version"].(string)
	if !ok || got == "" {
		t.Fatalf("server_version missing or empty: %#v", me["server_version"])
	}
	if got != version.Version {
		t.Fatalf("server_version=%q want %q", got, version.Version)
	}
}
