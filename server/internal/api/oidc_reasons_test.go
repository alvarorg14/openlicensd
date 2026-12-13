package api

import (
	"errors"
	"fmt"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/store"
)

func TestOIDCFailureReasons(t *testing.T) {
	tests := []struct {
		err    error
		want   string
		policy bool
	}{
		{oidc.ErrEmailMissing, "email_missing", true}, {oidc.ErrEmailUnverified, "email_unverified", true},
		{oidc.ErrInvalidTenant, "invalid_tenant", true}, {oidc.ErrInvalidObjectID, "invalid_object_id", true},
		{auth.ErrAccountLinkRequired, "account_link_required", false}, {auth.ErrAutoProvisionDisabled, "auto_provision_disabled", false},
		{auth.ErrUserDisabled, "user_disabled", false}, {auth.ErrIdentityRevoked, "identity_revoked", false},
		{auth.ErrIdentityDetached, "identity_detached", false}, {store.ErrIdentityInactive, "identity_inactive", false},
		{auth.ErrIdentityConflict, "identity_conflict", false}, {store.ErrConflict, "identity_conflict", false},
		{errors.New("private database details"), "store_error", false},
	}
	for _, tt := range tests {
		err := fmt.Errorf("wrapped: %w", tt.err)
		got := oidcResolutionReason(err)
		if tt.policy {
			got = oidcPolicyReason(err)
		}
		if got != tt.want {
			t.Errorf("%v: got %q want %q", tt.err, got, tt.want)
		}
	}
}
