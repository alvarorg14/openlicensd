package oidc

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/google/uuid"
)

var (
	ErrInvalidTenant   = errors.New("invalid tenant")
	ErrInvalidObjectID = errors.New("invalid object id")
	ErrEmailMissing    = errors.New("email missing")
)

// Policy applies provider-specific identity rules after cryptographic validation.
type Policy struct{ Type, IdentityPolicy, EmailAuthority, Issuer, TenantID string }

func (p Policy) Validate(c *Claims) error {
	if c == nil || c.Issuer != p.Issuer || strings.TrimSpace(c.Subject) == "" {
		return fmt.Errorf("invalid issuer or subject")
	}
	if c.EmailVerified != nil && !*c.EmailVerified {
		return ErrEmailUnverified
	}
	if p.IdentityPolicy == "trusted_issuer" && p.Type != "entra" {
		return fmt.Errorf("unsupported trusted issuer")
	}
	if p.Type == "entra" {
		tid, err := uuid.Parse(c.TenantID)
		if err != nil || tid == uuid.Nil || tid.String() != p.TenantID {
			return ErrInvalidTenant
		}
		oid, err := uuid.Parse(c.ObjectID)
		if err != nil || oid == uuid.Nil {
			return ErrInvalidObjectID
		}
	}
	if p.IdentityPolicy != "trusted_issuer" {
		if c.Email == "" {
			return ErrEmailMissing
		}
		if c.EmailVerified == nil || !*c.EmailVerified {
			return ErrEmailUnverified
		}
		address, err := mail.ParseAddress(c.Email)
		if err != nil || address.Address != c.Email || address.Name != "" {
			return fmt.Errorf("invalid email claim")
		}
	}
	return nil
}
func (p Policy) CanTrustEmail(c *Claims) bool {
	if c.EmailVerified == nil || !*c.EmailVerified {
		return false
	}
	switch p.EmailAuthority {
	case "google":
		return googleEmailAuthority(c.Issuer, c.Email, c.HostedDomain)
	case "provider_verified":
		return c.Email != ""
	default:
		return false
	}
}
