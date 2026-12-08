package auth

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/store"
)

// ResolveOIDCUser uses only validated issuer and subject for identity resolution.
func ResolveOIDCUser(ctx context.Context, st *store.Store, cfg config.OIDCConfig, policy oidc.Policy, claims *oidc.Claims) (*store.User, error) {
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, claims.Issuer, claims.Subject)
	if err != nil {
		return nil, err
	}
	var user *store.User
	if identity != nil {
		if identity.State != store.IdentityActive {
			return nil, store.ErrIdentityInactive
		}
		user, err = st.GetUserByID(ctx, identity.UserID)
		if err != nil {
			return nil, err
		}
	} else {
		var existing *store.User
		if claims.Email != "" {
			existing, err = st.GetUserByEmail(ctx, claims.Email)
			if err != nil {
				return nil, err
			}
		}
		identityData := store.UserIdentity{ProviderID: cfg.ID, Issuer: claims.Issuer, Subject: claims.Subject, Email: nonempty(claims.Email), EmailVerified: claims.EmailVerified, PreferredUsername: nonempty(claims.PreferredUsername), TenantID: nonempty(claims.TenantID), ObjectID: nonempty(claims.ObjectID)}
		if existing != nil {
			if !cfg.AutoLinkByEmail || !policy.CanTrustEmail(claims) {
				return nil, fmt.Errorf("account linking required")
			}
			user, err = st.LinkOIDCByEmail(ctx, existing.ID, identityData)
			if err != nil {
				return nil, err
			}
		} else {
			if !cfg.AutoProvision {
				return nil, fmt.Errorf("automatic provisioning disabled")
			}

			role := initialOIDCRole(cfg, claims)
			for _, sub := range cfg.AdminSubjects {
				if sub == claims.Subject {
					role = store.RoleAdmin
				}
			}
			for _, id := range cfg.AdminObjectIDs {
				if strings.EqualFold(id, claims.ObjectID) {
					role = store.RoleAdmin
				}
			}
			if policy.CanTrustEmail(claims) && cfg.IsAdminEmail(claims.Email) {
				role = store.RoleAdmin
			}
			var accountEmail *string
			if policy.CanTrustEmail(claims) {
				accountEmail = &claims.Email
			}
			user, err = st.ProvisionOIDCUser(ctx, accountEmail, claims.Name, role, identityData)
			if err != nil {
				identity, lookupErr := st.GetIdentityByIssuerAndSubject(ctx, claims.Issuer, claims.Subject)
				if lookupErr != nil {
					return nil, lookupErr
				}
				if identity == nil || identity.State != store.IdentityActive {
					return nil, err
				}
				user, err = st.GetUserByID(ctx, identity.UserID)
				if err != nil {
					return nil, err
				}
			}
		}
	}
	if user == nil || user.DisabledAt != nil {
		return nil, fmt.Errorf("user unavailable")
	}
	identity, err = st.GetIdentityByIssuerAndSubject(ctx, claims.Issuer, claims.Subject)
	if err != nil {
		return nil, err
	}
	if identity == nil || identity.State != store.IdentityActive || identity.UserID != user.ID {
		return nil, fmt.Errorf("identity missing or inactive")
	}
	// Never overwrite an account email, and do not update a profile after the
	// identity has been detached, revoked, or transferred.
	user, err = st.SyncOIDCIdentityProfile(ctx, user.ID, identity.ID, claims.Name, nonempty(claims.Picture), nonempty(claims.Email), claims.EmailVerified, nonempty(claims.PreferredUsername), nonempty(claims.TenantID), nonempty(claims.ObjectID))
	if err != nil {
		return nil, err
	}
	return user, nil
}

func initialOIDCRole(cfg config.OIDCConfig, claims *oidc.Claims) store.Role {
	role := store.Role(cfg.DefaultRole)
	if cfg.RoleMappingClaim == "" {
		return role
	}
	values, ok := claims.AuthorizationValues(cfg.RoleMappingClaim)
	if !ok {
		slog.Warn("OIDC role mapping claim missing or incomplete", "provider", cfg.ID, "claim", cfg.RoleMappingClaim)
		return role
	}
	priority := map[store.Role]int{store.RoleViewer: 1, store.RoleOperator: 2, store.RoleAdmin: 3}
	best := 0
	for _, value := range values {
		candidate := store.Role(cfg.RoleMapping[value])
		if priority[candidate] > best {
			best = priority[candidate]
			role = candidate
		}
	}
	return role
}

// OIDCAccessAllowed is evaluated on every login, independently of role assignment.
func OIDCAccessAllowed(cfg config.OIDCConfig, claims *oidc.Claims) bool {
	if cfg.AccessPolicyClaim == "" {
		return true
	}
	values, ok := claims.AuthorizationValues(cfg.AccessPolicyClaim)
	if !ok {
		slog.Warn("OIDC access policy claim missing or incomplete", "provider", cfg.ID, "claim", cfg.AccessPolicyClaim)
		return false
	}
	for _, value := range values {
		for _, allowed := range cfg.AccessAllowedValues {
			if value == allowed {
				return true
			}
		}
	}
	return false
}
func nonempty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
