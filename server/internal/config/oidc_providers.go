package config

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var providerIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// HasAdminProvisioningSelector identifies an explicit potential first-admin path.
// The provider and its access policy must still admit a matching real identity.
func (o OIDCConfig) HasAdminProvisioningSelector() bool {
	if len(o.AdminSubjects) > 0 || len(o.AdminObjectIDs) > 0 || ((o.EmailAuthority == "google" || o.EmailAuthority == "provider_verified") && len(o.AdminEmails) > 0) {
		return true
	}
	if o.RoleMappingClaim == "" {
		return false
	}
	for _, role := range o.RoleMapping {
		if role == "admin" {
			return true
		}
	}
	return false
}

// EffectiveProviders returns providers in configured order, retaining the legacy default.
func (o OIDCConfig) EffectiveProviders() []OIDCConfig {
	if !o.Enabled {
		return nil
	}
	if o.Providers == nil {
		p := o
		p.ID = "default"
		p.Providers = nil
		return []OIDCConfig{p}
	}
	var result []OIDCConfig
	for _, p := range o.Providers {
		if p.Enabled {
			result = append(result, p)
		}
	}
	return result
}

func (o *OIDCConfig) loadProviders(env *envReader) error {
	raw := os.Getenv("OPENLICENSD_OIDC_PROVIDERS")
	if raw == "" {
		return nil
	}
	for _, suffix := range []string{"ISSUER_URL", "CLIENT_ID", "CLIENT_SECRET", "REDIRECT_URL", "SCOPES", "DEFAULT_ROLE", "PROVIDER_NAME", "PROVIDER_TYPE", "IDENTITY_POLICY", "EMAIL_AUTHORITY", "TENANT_ID", "ADMIN_EMAILS", "ADMIN_SUBJECTS", "ADMIN_OBJECT_IDS", "AUTO_PROVISION", "AUTO_LINK_BY_EMAIL", "ROLE_SYNC", "ROLE_MAPPING_CLAIM", "ROLE_MAPPING", "ACCESS_POLICY_CLAIM", "ACCESS_ALLOWED_VALUES"} {
		if os.Getenv("OPENLICENSD_OIDC_"+suffix) != "" {
			return fmt.Errorf("OPENLICENSD_OIDC_PROVIDERS cannot be combined with legacy OIDC setting %s", suffix)
		}
	}
	seen := map[string]bool{}
	for _, entry := range strings.Split(raw, ",") {
		id := strings.TrimSpace(entry)
		if !providerIDPattern.MatchString(id) || id == "default" || id == "login" || id == "callback" || id == "provider" {
			return fmt.Errorf("invalid or reserved OIDC provider ID %q", id)
		}
		if seen[id] {
			return fmt.Errorf("duplicate OIDC provider ID %q", id)
		}
		seen[id] = true
		prefix := "OPENLICENSD_OIDC_" + strings.ToUpper(id) + "_"
		p := OIDCConfig{ID: id, Enabled: env.boolEnv(prefix+"ENABLED", true), ProviderName: getEnv(prefix+"NAME", id), ProviderType: getEnv(prefix+"TYPE", "generic"), IssuerURL: os.Getenv(prefix + "ISSUER_URL"), ClientID: os.Getenv(prefix + "CLIENT_ID"), ClientSecret: os.Getenv(prefix + "CLIENT_SECRET"), RedirectURL: os.Getenv(prefix + "REDIRECT_URL"), Scopes: parseOIDCScopes(os.Getenv(prefix + "SCOPES")), IdentityPolicy: getEnv(prefix+"IDENTITY_POLICY", "verified_email"), EmailAuthority: os.Getenv(prefix + "EMAIL_AUTHORITY"), TenantID: os.Getenv(prefix + "TENANT_ID"), AutoProvision: env.boolEnv(prefix+"AUTO_PROVISION", true), AutoLinkByEmail: env.boolEnv(prefix+"AUTO_LINK_BY_EMAIL", false), DefaultRole: getEnv(prefix+"DEFAULT_ROLE", "viewer"), AdminEmails: parseOIDCSelectors(os.Getenv(prefix+"ADMIN_EMAILS"), true), AdminSubjects: parseOIDCSelectors(os.Getenv(prefix+"ADMIN_SUBJECTS"), false), AdminObjectIDs: parseOIDCSelectors(os.Getenv(prefix+"ADMIN_OBJECT_IDS"), true)}
		p.RoleSync = getEnv(prefix+"ROLE_SYNC", "on_create")
		p.RoleMappingClaim = os.Getenv(prefix + "ROLE_MAPPING_CLAIM")
		p.AccessPolicyClaim = os.Getenv(prefix + "ACCESS_POLICY_CLAIM")
		p.AccessAllowedValues = parseCSV(os.Getenv(prefix + "ACCESS_ALLOWED_VALUES"))
		var err error
		p.RoleMapping, err = parseRoleMapping(os.Getenv(prefix + "ROLE_MAPPING"))
		if err != nil {
			return fmt.Errorf("OIDC provider %q role mapping: %w", id, err)
		}
		if p.EmailAuthority == "" {
			p.EmailAuthority = "none"
			if p.IssuerURL == "https://accounts.google.com" {
				p.EmailAuthority = "google"
			}
		}
		o.Providers = append(o.Providers, p)
	}
	return nil
}

func parseRoleMapping(raw string) (map[string]string, error) {
	if raw == "" {
		return nil, nil
	}
	var mapping map[string]string
	if err := json.Unmarshal([]byte(raw), &mapping); err != nil || len(mapping) == 0 {
		return nil, fmt.Errorf("must be a non-empty JSON object mapping strings to roles")
	}
	return mapping, nil
}

func (o OIDCConfig) validateAuthorization() error {
	if o.RoleSync != "" && o.RoleSync != "on_create" {
		return fmt.Errorf("OIDC role sync must be on_create")
	}
	validClaim := func(s string) bool { return s == "roles" || s == "groups" }
	if (o.RoleMappingClaim != "" || len(o.RoleMapping) != 0) && (!validClaim(o.RoleMappingClaim) || len(o.RoleMapping) == 0) {
		return fmt.Errorf("OIDC role mapping requires roles or groups claim and a non-empty mapping")
	}
	for value, role := range o.RoleMapping {
		if strings.TrimSpace(value) != value || value == "" || !isValidRole(role) {
			return fmt.Errorf("invalid OIDC role mapping")
		}
	}
	if (o.AccessPolicyClaim != "" || len(o.AccessAllowedValues) != 0) && (!validClaim(o.AccessPolicyClaim) || len(o.AccessAllowedValues) == 0) {
		return fmt.Errorf("OIDC access policy requires roles or groups claim and allowed values")
	}
	return nil
}
func (o OIDCConfig) validateProviders() error {
	if !o.Enabled {
		return nil
	}
	if o.Providers == nil {
		return o.validate()
	}
	seen := map[string]bool{}
	for _, p := range o.Providers {
		if !p.Enabled {
			continue
		}
		if err := p.validate(); err != nil {
			return fmt.Errorf("OIDC provider %q: %w", p.ID, err)
		}
		if seen[p.IssuerURL] {
			return fmt.Errorf("duplicate OIDC issuer for provider %q", p.ID)
		}
		seen[p.IssuerURL] = true
	}
	return nil
}
