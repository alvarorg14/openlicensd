package auth

import (
	"context"
	"fmt"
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

			role := store.Role(cfg.DefaultRole)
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
				if identity == nil {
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
	// Never overwrite an account email that may have been managed concurrently.
	user, err = st.SyncOIDCProfile(ctx, user.ID, claims.Name, nonempty(claims.Picture))
	if err != nil {
		return nil, err
	}
	if user == nil || user.DisabledAt != nil {
		return nil, fmt.Errorf("user unavailable")
	}
	identity, err = st.GetIdentityByIssuerAndSubject(ctx, claims.Issuer, claims.Subject)
	if err != nil {
		return nil, err
	}
	if identity == nil {
		return nil, fmt.Errorf("identity missing")
	}
	if err = st.UpdateIdentityProfile(ctx, identity.ID, nonempty(claims.Email), claims.EmailVerified, nonempty(claims.PreferredUsername), nonempty(claims.TenantID), nonempty(claims.ObjectID)); err != nil {
		return nil, err
	}
	if err = st.UpdateIdentityLastLogin(ctx, identity.ID); err != nil {
		return nil, err
	}
	return user, nil
}
func nonempty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
