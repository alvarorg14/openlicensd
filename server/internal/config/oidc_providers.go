package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

var providerIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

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
	for _, suffix := range []string{"ISSUER_URL", "CLIENT_ID", "CLIENT_SECRET", "REDIRECT_URL", "SCOPES", "DEFAULT_ROLE", "PROVIDER_NAME", "PROVIDER_TYPE", "IDENTITY_POLICY", "EMAIL_AUTHORITY", "TENANT_ID", "ADMIN_EMAILS", "ADMIN_SUBJECTS", "ADMIN_OBJECT_IDS", "AUTO_PROVISION", "AUTO_LINK_BY_EMAIL"} {
		if os.Getenv("OPENLICENSD_OIDC_"+suffix) != "" {
			return fmt.Errorf("OPENLICENSD_OIDC_PROVIDERS cannot be combined with legacy OIDC setting %s", suffix)
		}
	}
	seen := map[string]bool{}
	for _, entry := range strings.Split(raw, ",") {
		id := strings.TrimSpace(entry)
		if !providerIDPattern.MatchString(id) || id == "default" || id == "login" || id == "callback" {
			return fmt.Errorf("invalid or reserved OIDC provider ID %q", id)
		}
		if seen[id] {
			return fmt.Errorf("duplicate OIDC provider ID %q", id)
		}
		seen[id] = true
		prefix := "OPENLICENSD_OIDC_" + strings.ToUpper(id) + "_"
		p := OIDCConfig{ID: id, Enabled: env.boolEnv(prefix+"ENABLED", true), ProviderName: getEnv(prefix+"NAME", id), ProviderType: getEnv(prefix+"TYPE", "generic"), IssuerURL: os.Getenv(prefix + "ISSUER_URL"), ClientID: os.Getenv(prefix + "CLIENT_ID"), ClientSecret: os.Getenv(prefix + "CLIENT_SECRET"), RedirectURL: os.Getenv(prefix + "REDIRECT_URL"), Scopes: parseOIDCScopes(os.Getenv(prefix + "SCOPES")), IdentityPolicy: getEnv(prefix+"IDENTITY_POLICY", "verified_email"), EmailAuthority: os.Getenv(prefix + "EMAIL_AUTHORITY"), TenantID: os.Getenv(prefix + "TENANT_ID"), AutoProvision: env.boolEnv(prefix+"AUTO_PROVISION", true), AutoLinkByEmail: env.boolEnv(prefix+"AUTO_LINK_BY_EMAIL", false), DefaultRole: getEnv(prefix+"DEFAULT_ROLE", "viewer"), AdminEmails: parseLowerCSV(os.Getenv(prefix + "ADMIN_EMAILS")), AdminSubjects: parseCSV(os.Getenv(prefix + "ADMIN_SUBJECTS")), AdminObjectIDs: parseLowerCSV(os.Getenv(prefix + "ADMIN_OBJECT_IDS"))}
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
		u, err := url.Parse(p.RedirectURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.EscapedPath() != "/api/v1/auth/oidc/"+p.ID+"/callback" {
			return fmt.Errorf("OIDC provider %q redirect URL must use its provider callback path", p.ID)
		}
	}
	return nil
}
