package config

import (
	"fmt"
	"net/mail"
	"net/netip"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

func isMicrosoftIssuer(issuer string) bool {
	u, err := url.Parse(issuer)
	if err != nil {
		return false
	}
	switch strings.TrimSuffix(strings.ToLower(u.Hostname()), ".") {
	case "login.microsoftonline.com", "sts.windows.net", "login.windows.net", "login.microsoftonline.us", "login.partner.microsoftonline.cn", "login.chinacloudapi.cn":
		return true
	default:
		return false
	}
}

func (o OIDCConfig) validateSelectors() error {
	for _, group := range []struct {
		name   string
		values []string
	}{
		{"administrator email", o.AdminEmails}, {"administrator subject", o.AdminSubjects}, {"administrator object ID", o.AdminObjectIDs},
	} {
		seen := make(map[string]bool, len(group.values))
		for _, value := range group.values {
			if value == "" || seen[value] {
				return fmt.Errorf("OIDC %s selectors must be nonempty and unique", group.name)
			}
			seen[value] = true
			if group.name == "administrator email" {
				address, err := mail.ParseAddress(value)
				if err != nil || address.Name != "" || address.Address != value {
					return fmt.Errorf("invalid OIDC administrator email selector")
				}
			}
			if group.name == "administrator subject" {
				if len(value) > 255 {
					return fmt.Errorf("OIDC administrator subject must be at most 255 ASCII characters")
				}
				for _, b := range []byte(value) {
					if b < 0x20 || b > 0x7e {
						return fmt.Errorf("OIDC administrator subject must contain printable ASCII characters")
					}
				}
			}
		}
	}
	if o.TenantID != "" {
		id, err := uuid.Parse(o.TenantID)
		if err != nil || id == uuid.Nil || id.String() != o.TenantID {
			return fmt.Errorf("OIDC tenant ID must be a canonical UUID")
		}
	}
	return nil
}

// configuredOIDCURL accepts HTTP only on loopback for local development.
func configuredOIDCURL(raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) != raw || strings.Contains(raw, "#") {
		return nil, fmt.Errorf("URL must not contain surrounding whitespace or a fragment")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, fmt.Errorf("URL must be absolute with a host and without credentials, query, or fragment")
	}
	if u.Scheme == "https" {
		return u, nil
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		ip, err := netip.ParseAddr(host)
		if strings.EqualFold(host, "localhost") || (err == nil && ip.IsLoopback()) {
			return u, nil
		}
	}
	return nil, fmt.Errorf("URL must use HTTPS (HTTP is allowed only on loopback for development)")
}

func (o OIDCConfig) validateURLsAndScopes() error {
	if _, err := configuredOIDCURL(o.IssuerURL); err != nil {
		return fmt.Errorf("invalid OIDC issuer URL: %w", err)
	}
	redirect, err := configuredOIDCURL(o.RedirectURL)
	if err != nil {
		return fmt.Errorf("invalid OIDC redirect URL: %w", err)
	}
	path := "/api/v1/auth/oidc/callback"
	if o.ID != "" && o.ID != "default" {
		path = "/api/v1/auth/oidc/" + o.ID + "/callback"
	}
	if redirect.Path != path || redirect.EscapedPath() != path {
		return fmt.Errorf("OIDC redirect URL must use callback path %s without encoded path segments", path)
	}
	seen := make(map[string]bool, len(o.Scopes))
	for _, scope := range o.Scopes {
		if scope == "" || seen[scope] {
			return fmt.Errorf("OIDC scopes must be nonempty and unique")
		}
		seen[scope] = true
		for _, b := range []byte(scope) {
			if b != 0x21 && (b < 0x23 || b > 0x5b) && (b < 0x5d || b > 0x7e) {
				return fmt.Errorf("invalid OIDC scope syntax")
			}
		}
	}
	if !seen["openid"] {
		return fmt.Errorf("OIDC scopes must include openid")
	}
	return nil
}
