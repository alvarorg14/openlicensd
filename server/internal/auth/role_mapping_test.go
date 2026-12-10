package auth

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/store"
)

func TestInitialOIDCRoleAndAccess(t *testing.T) {
	cfg := config.OIDCConfig{DefaultRole: "viewer", RoleMappingClaim: "roles", RoleMapping: map[string]string{"A": "admin", "O": "operator", "V": "viewer"}, AccessPolicyClaim: "roles", AccessAllowedValues: []string{"A", "O", "V"}}
	tests := []struct {
		name, raw string
		role      store.Role
		access    bool
	}{
		{"admin", `"A"`, store.RoleAdmin, true},
		{"operator", `["O"]`, store.RoleOperator, true},
		{"viewer", `["V"]`, store.RoleViewer, true},
		{"precedence", `["V","A","O"]`, store.RoleAdmin, true},
		{"unknown", `["unknown"]`, store.RoleViewer, false},
		{"mixed malformed", `["A",null]`, store.RoleViewer, false},
		{"wrong type", `{"A":true}`, store.RoleViewer, false},
		{"missing", ``, store.RoleViewer, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			claims := &oidc.Claims{AuthorizationClaims: map[string]json.RawMessage{}}
			if tc.raw != "" {
				claims.AuthorizationClaims["roles"] = json.RawMessage(tc.raw)
			}
			if got := initialOIDCRole(context.Background(), cfg, claims); got != tc.role {
				t.Fatalf("role = %s, want %s", got, tc.role)
			}
			if got := OIDCAccessAllowed(context.Background(), cfg, claims); got != tc.access {
				t.Fatalf("access = %v, want %v", got, tc.access)
			}
		})
	}
	claims := &oidc.Claims{AuthorizationClaims: map[string]json.RawMessage{"groups": json.RawMessage(`["A"]`), "_claim_names": json.RawMessage(`{"groups":"src1"}`), "_claim_sources": json.RawMessage(`{"src1":{"endpoint":"https://attacker.example"}}`)}}
	cfg.RoleMappingClaim = "groups"
	cfg.AccessPolicyClaim = "groups"
	if initialOIDCRole(context.Background(), cfg, claims) != store.RoleViewer || OIDCAccessAllowed(context.Background(), cfg, claims) {
		t.Fatal("group overage granted authorization")
	}
}
