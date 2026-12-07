package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// ErrEmailUnverified is returned when the ID token email_verified claim is missing or false.
var ErrEmailUnverified = errors.New("email_verified claim must be true")

type Config struct {
	IssuerURL    string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
}

type Client struct {
	provider *gooidc.Provider
	oauth2   oauth2.Config
	verifier *gooidc.IDTokenVerifier
}

type Claims struct {
	ProviderID, Issuer, Subject      string
	Email                            string
	EmailVerified                    *bool
	Name, PreferredUsername, Picture string
	TenantID, ObjectID, HostedDomain string
}

type idTokenClaims struct {
	Email             string          `json:"email"`
	EmailVerified     json.RawMessage `json:"email_verified"`
	Name              string          `json:"name"`
	PreferredUsername string          `json:"preferred_username"`
	Picture           string          `json:"picture"`
	TenantID          string          `json:"tid"`
	ObjectID          string          `json:"oid"`
	HostedDomain      string          `json:"hd"`
	AuthorizedParty   string          `json:"azp"`
}

func New(ctx context.Context, cfg Config) (*Client, error) {
	if cfg.IssuerURL == "" {
		return nil, fmt.Errorf("issuer url is required")
	}

	provider, err := gooidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("discover oidc provider: %w", err)
	}

	oauth2Cfg := oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  cfg.RedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       cfg.Scopes,
	}

	verifier := provider.Verifier(&gooidc.Config{ClientID: cfg.ClientID})

	return &Client{
		provider: provider,
		oauth2:   oauth2Cfg,
		verifier: verifier,
	}, nil
}

func (c *Client) AuthCodeURL(state, nonce, verifier string) string {
	return c.oauth2.AuthCodeURL(state,
		oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.S256ChallengeOption(verifier),
	)
}

func (c *Client) Exchange(ctx context.Context, code, verifier, nonce string) (*Claims, error) {
	token, err := c.oauth2.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("exchange code: %w", err)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return nil, fmt.Errorf("id_token missing from token response")
	}

	idToken, err := c.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("verify id token: %w", err)
	}

	if idToken.Nonce != nonce {
		return nil, fmt.Errorf("invalid id token nonce")
	}

	var claims idTokenClaims
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("parse id token claims: %w", err)
	}

	if (len(idToken.Audience) > 1 && claims.AuthorizedParty != c.oauth2.ClientID) || (claims.AuthorizedParty != "" && claims.AuthorizedParty != c.oauth2.ClientID) {
		return nil, fmt.Errorf("invalid authorized party")
	}
	verified, err := parseEmailVerified(claims.EmailVerified)
	if err != nil {
		return nil, err
	}

	email := strings.ToLower(strings.TrimSpace(claims.Email))
	name := strings.TrimSpace(claims.Name)
	if name == "" {
		name = strings.TrimSpace(claims.PreferredUsername)
	}
	if name == "" {
		name = email
	}
	if name == "" {
		name = "SSO user"
	}
	return &Claims{ProviderID: "default", Issuer: idToken.Issuer, Subject: idToken.Subject, Email: email, EmailVerified: verified, Name: name, PreferredUsername: claims.PreferredUsername, Picture: sanitizePictureURL(claims.Picture), TenantID: claims.TenantID, ObjectID: claims.ObjectID, HostedDomain: claims.HostedDomain}, nil

}

func parseEmailVerified(raw json.RawMessage) (*bool, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if string(raw) == "null" {
		return nil, fmt.Errorf("invalid email_verified claim")
	}
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("invalid email_verified claim")
	}
	return &value, nil
}

func sanitizePictureURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return ""
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return ""
	}

	return raw
}

// googleEmailAuthority accepts Gmail and Google Workspace addresses only.
func googleEmailAuthority(issuer, email, hostedDomain string) bool {
	if issuer != "https://accounts.google.com" {
		return false
	}
	parts := strings.Split(email, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	return parts[1] == "gmail.com" || (hostedDomain != "" && strings.EqualFold(parts[1], hostedDomain))
}
