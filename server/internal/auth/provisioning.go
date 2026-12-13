package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/logging"
	"github.com/alvarorg14/openlicensd/server/internal/oidc"
	"github.com/alvarorg14/openlicensd/server/internal/store"
)

var (
	ErrAccountLinkRequired   = errors.New("account linking required")
	ErrAutoProvisionDisabled = errors.New("automatic provisioning disabled")
	ErrUserDisabled          = errors.New("user disabled")
	ErrIdentityRevoked       = errors.New("identity revoked")
	ErrIdentityDetached      = errors.New("identity detached")
	ErrIdentityConflict      = errors.New("identity ownership conflict")
)

type ResolvedOIDCUser struct {
	*store.User
	Identity *store.UserIdentity
}

// ResolveOIDCUser returns the validated issuer/subject identity used by the session.
func ResolveOIDCUser(ctx context.Context, st *store.Store, cfg config.OIDCConfig, policy oidc.Policy, claims *oidc.Claims) (*ResolvedOIDCUser, error) {
	identity, err := st.GetIdentityByIssuerAndSubject(ctx, claims.Issuer, claims.Subject)
	if err != nil {
		return nil, err
	}
	var user *store.User
	if identity != nil {
		if identity.State != store.IdentityActive {
			if identity.State == store.IdentityRevoked {
				return nil, fmt.Errorf("%w: %w", store.ErrIdentityInactive, ErrIdentityRevoked)
			}
			return nil, fmt.Errorf("%w: %w", store.ErrIdentityInactive, ErrIdentityDetached)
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
				return nil, ErrAccountLinkRequired
			}
			user, err = st.LinkOIDCByEmail(ctx, existing.ID, identityData)
			if err != nil {
				if !errors.Is(err, store.ErrAccountLinkNotAllowed) && !errors.Is(err, store.ErrConflict) {
					return nil, err
				}
				var lookupErr error
				identity, lookupErr = st.GetIdentityByIssuerAndSubject(ctx, claims.Issuer, claims.Subject)
				if lookupErr != nil {
					return nil, lookupErr
				}
				if identity == nil || identity.State != store.IdentityActive || identity.UserID != existing.ID {
					return nil, ErrAccountLinkRequired
				}
				user = existing
			}
		} else {
			if !cfg.AutoProvision {
				return nil, ErrAutoProvisionDisabled
			}

			role := initialOIDCRole(ctx, cfg, claims)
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
			user, err = st.ProvisionOIDCUser(ctx, accountEmail, claims.Name, role, identityData, nonempty(claims.Picture))
			if err != nil {
				if !errors.Is(err, store.ErrConflict) {
					return nil, err
				}
				var lookupErr error
				identity, lookupErr = st.GetIdentityByIssuerAndSubject(ctx, claims.Issuer, claims.Subject)
				if lookupErr != nil {
					return nil, lookupErr
				}
				if identity == nil {
					return nil, ErrAccountLinkRequired
				}
				if identity.State != store.IdentityActive {
					return nil, fmt.Errorf("%w: %w", store.ErrIdentityInactive, identityStateError(identity.State))
				}
				user, err = st.GetUserByID(ctx, identity.UserID)
				if err != nil {
					return nil, err
				}
			}
		}
	}
	if user == nil || user.DisabledAt != nil {
		return nil, ErrUserDisabled
	}
	if identity == nil {
		identity, err = st.GetIdentityByIssuerAndSubject(ctx, claims.Issuer, claims.Subject)
		if err != nil {
			return nil, err
		}
	}
	if identity == nil || identity.UserID != user.ID {
		return nil, ErrIdentityConflict
	}
	if identity.State != store.IdentityActive {
		return nil, fmt.Errorf("%w: %w", store.ErrIdentityInactive, identityStateError(identity.State))
	}
	// Never overwrite an account email, and do not update a profile after the
	// identity has been detached, revoked, or transferred.
	user, err = st.SyncOIDCIdentityProfile(ctx, user.ID, identity.ID, nonempty(claims.Picture), nonempty(claims.Email), claims.EmailVerified, nonempty(claims.PreferredUsername), nonempty(claims.TenantID), nonempty(claims.ObjectID))
	if err != nil {
		return nil, err
	}
	return &ResolvedOIDCUser{User: user, Identity: identity}, nil
}

func identityStateError(state string) error {
	if state == store.IdentityRevoked {
		return ErrIdentityRevoked
	}
	return ErrIdentityDetached
}

func initialOIDCRole(ctx context.Context, cfg config.OIDCConfig, claims *oidc.Claims) store.Role {
	role := store.Role(cfg.DefaultRole)
	if cfg.RoleMappingClaim == "" {
		return role
	}
	values, ok := claims.AuthorizationValues(cfg.RoleMappingClaim)
	if !ok {
		logging.FromContext(ctx).Warn("OIDC role mapping claim missing or incomplete", "claim", cfg.RoleMappingClaim)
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
func OIDCAccessAllowed(ctx context.Context, cfg config.OIDCConfig, claims *oidc.Claims) bool {
	if cfg.AccessPolicyClaim == "" {
		return true
	}
	values, ok := claims.AuthorizationValues(cfg.AccessPolicyClaim)
	if !ok {
		logging.FromContext(ctx).Warn("OIDC access policy claim missing or incomplete", "claim", cfg.AccessPolicyClaim)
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
