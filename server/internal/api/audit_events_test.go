package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/store"
)

func TestAuditEventOnProductCreateSession(t *testing.T) {
	env := setupTestEnv(t)
	handler := env.Handler
	adminCookies := login(t, handler, env.Email, env.Password)
	operator := createAPIUser(t, handler, adminCookies, "audit-operator", "operator")
	operatorID := operator["id"].(string)
	operatorCookies := login(t, handler, operator["email"].(string), "valid-pass")

	productCode := fmt.Sprintf("audit-product-%d", time.Now().UnixNano())
	createResp := doJSON(t, handler, http.MethodPost, "/api/v1/products", map[string]any{
		"name": "Audit Product",
		"code": productCode,
	}, operatorCookies)
	if createResp.Code != http.StatusCreated {
		t.Fatalf("create product status=%d body=%s", createResp.Code, createResp.Body.String())
	}

	var product map[string]any
	if err := json.Unmarshal(createResp.Body.Bytes(), &product); err != nil {
		t.Fatalf("decode product: %v", err)
	}

	auditPath := "/api/v1/audit-events?action=product.create&actor_user_id=" + operatorID
	event := requireSingleAuditEvent(t, doJSON(t, handler, http.MethodGet, auditPath, nil, adminCookies))
	if event["action"] != "product.create" {
		t.Fatalf("action=%v want product.create", event["action"])
	}
	if event["resource_type"] != "product" {
		t.Fatalf("resource_type=%v want product", event["resource_type"])
	}
	if event["resource_id"] != product["id"] {
		t.Fatalf("resource_id=%v want %v", event["resource_id"], product["id"])
	}
	if event["auth_method"] != "session" {
		t.Fatalf("auth_method=%v want session", event["auth_method"])
	}
	if event["actor_user_id"] != operatorID {
		t.Fatalf("actor_user_id=%v want %s", event["actor_user_id"], operatorID)
	}
	if event["actor_email"] == nil {
		t.Fatal("expected actor_email for session auth")
	}

	deleteResp := doJSON(t, handler, http.MethodDelete, "/api/v1/users/"+operatorID, nil, adminCookies)
	if deleteResp.Code != http.StatusNoContent {
		t.Fatalf("delete user with audit history status=%d body=%s", deleteResp.Code, deleteResp.Body.String())
	}
	meResp := doJSON(t, handler, http.MethodGet, "/api/v1/auth/me", nil, operatorCookies)
	if meResp.Code != http.StatusUnauthorized {
		t.Fatalf("deleted user's session status=%d want 401", meResp.Code)
	}
	afterDeletion := requireSingleAuditEvent(t, doJSON(t, handler, http.MethodGet, auditPath, nil, adminCookies))
	if !reflect.DeepEqual(event, afterDeletion) {
		t.Fatalf("audit event changed after user deletion: before=%v after=%v", event, afterDeletion)
	}
}

func TestAuditEventOnProductCreateBearerToken(t *testing.T) {
	env := setupTestEnv(t)
	handler := env.Handler

	operatorToken := createTestAPIToken(t, env.Store, "audit-op-"+fmt.Sprint(time.Now().UnixNano()), store.RoleOperator)

	productCode := fmt.Sprintf("audit-bearer-%d", time.Now().UnixNano())
	createResp := doJSONWithToken(t, handler, http.MethodPost, "/api/v1/products", map[string]any{
		"name": productCode,
		"code": productCode,
	}, operatorToken)
	if createResp.Code != http.StatusCreated {
		t.Fatalf("create product status=%d body=%s", createResp.Code, createResp.Body.String())
	}

	adminToken := createTestAPIToken(t, env.Store, "audit-admin-"+fmt.Sprint(time.Now().UnixNano()), store.RoleAdmin)
	auditPath := "/api/v1/audit-events?action=product.create&search=" + productCode
	event := requireSingleAuditEvent(t, doJSONWithToken(t, handler, http.MethodGet, auditPath, nil, adminToken))
	if event["auth_method"] != "api_token" {
		t.Fatalf("auth_method=%v want api_token", event["auth_method"])
	}
	if event["actor_user_id"] != nil {
		t.Fatalf("actor_user_id=%v want null for api token", event["actor_user_id"])
	}
	tokenID, ok := event["actor_token_id"].(string)
	if !ok || tokenID == "" {
		t.Fatal("expected actor_token_id for api token auth")
	}
	prefix, _ := event["actor_token_prefix"].(string)
	if prefix == "" {
		t.Fatal("expected actor_token_prefix for api token auth")
	}
	if prefix != operatorToken[:13] {
		t.Fatalf("actor_token_prefix=%q want %q", prefix, operatorToken[:13])
	}

	adminCookies := login(t, handler, env.Email, env.Password)
	deleteResp := doJSON(t, handler, http.MethodDelete, "/api/v1/api-tokens/"+tokenID, nil, adminCookies)
	if deleteResp.Code != http.StatusNoContent {
		t.Fatalf("delete API token with audit history status=%d body=%s", deleteResp.Code, deleteResp.Body.String())
	}
	meResp := doJSONWithToken(t, handler, http.MethodGet, "/api/v1/auth/me", nil, operatorToken)
	if meResp.Code != http.StatusUnauthorized {
		t.Fatalf("deleted API token status=%d want 401", meResp.Code)
	}
	afterDeletion := requireSingleAuditEvent(t, doJSONWithToken(t, handler, http.MethodGet, auditPath, nil, adminToken))
	if !reflect.DeepEqual(event, afterDeletion) {
		t.Fatalf("audit event changed after token deletion: before=%v after=%v", event, afterDeletion)
	}
}

func requireSingleAuditEvent(t *testing.T, resp *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if resp.Code != http.StatusOK {
		t.Fatalf("list audit events status=%d body=%s", resp.Code, resp.Body.String())
	}
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode audit list: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("expected one audit event, got %d", len(page.Items))
	}
	return page.Items[0]
}

func TestAuditEventListRequiresAdmin(t *testing.T) {
	env := setupTestEnv(t)
	handler := env.Handler
	adminCookies := login(t, handler, env.Email, env.Password)

	viewerEmail := fmt.Sprintf("audit-viewer-%d@example.com", time.Now().UnixNano())
	createViewer := doJSON(t, handler, http.MethodPost, "/api/v1/users", map[string]any{
		"email":    viewerEmail,
		"name":     "Viewer",
		"password": "viewer-password",
		"role":     "viewer",
	}, adminCookies)
	if createViewer.Code != http.StatusCreated {
		t.Fatalf("create viewer status=%d", createViewer.Code)
	}
	viewerCookies := login(t, handler, viewerEmail, "viewer-password")

	listResp := doJSON(t, handler, http.MethodGet, "/api/v1/audit-events", nil, viewerCookies)
	if listResp.Code != http.StatusForbidden {
		t.Fatalf("viewer list audit events status=%d want 403", listResp.Code)
	}
}

func TestFailedMutationDoesNotCreateAuditEvent(t *testing.T) {
	env := setupTestEnv(t)
	handler := env.Handler
	adminCookies := login(t, handler, env.Email, env.Password)

	beforeResp := doJSON(t, handler, http.MethodGet, "/api/v1/audit-events", nil, adminCookies)
	if beforeResp.Code != http.StatusOK {
		t.Fatalf("list audit events status=%d", beforeResp.Code)
	}
	var before map[string]any
	if err := json.Unmarshal(beforeResp.Body.Bytes(), &before); err != nil {
		t.Fatalf("decode before: %v", err)
	}
	beforeTotal := before["total"].(float64)

	failResp := doJSON(t, handler, http.MethodPost, "/api/v1/products", map[string]any{
		"name": "",
		"code": "",
	}, adminCookies)
	if failResp.Code != http.StatusBadRequest {
		t.Fatalf("create product status=%d want 400", failResp.Code)
	}

	afterResp := doJSON(t, handler, http.MethodGet, "/api/v1/audit-events", nil, adminCookies)
	if afterResp.Code != http.StatusOK {
		t.Fatalf("list audit events status=%d", afterResp.Code)
	}
	var after map[string]any
	if err := json.Unmarshal(afterResp.Body.Bytes(), &after); err != nil {
		t.Fatalf("decode after: %v", err)
	}
	afterTotal := after["total"].(float64)
	if afterTotal != beforeTotal {
		t.Fatalf("audit total changed from %v to %v after failed mutation", beforeTotal, afterTotal)
	}
}
