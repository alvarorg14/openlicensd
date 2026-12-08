package oidc

import "testing"

func TestEntraPolicy(t *testing.T) {
	tenant := "00000000-0000-4000-8000-000000000001"
	object := "00000000-0000-4000-8000-000000000002"
	issuer := "https://login.microsoftonline.com/" + tenant + "/v2.0"
	p := Policy{Type: "entra", IdentityPolicy: "trusted_issuer", EmailAuthority: "none", Issuer: issuer, TenantID: tenant}
	verified, unverified := true, false
	cases := []struct {
		name   string
		claims Claims
		valid  bool
	}{
		{"missing email and verification", Claims{Issuer: issuer, Subject: "sub", TenantID: tenant, ObjectID: object}, true},
		{"verified", Claims{Issuer: issuer, Subject: "sub", TenantID: tenant, ObjectID: object, EmailVerified: &verified}, true},
		{"explicit false", Claims{Issuer: issuer, Subject: "sub", TenantID: tenant, ObjectID: object, EmailVerified: &unverified}, false},
		{"wrong issuer", Claims{Issuer: "https://other", Subject: "sub", TenantID: tenant, ObjectID: object}, false},
		{"wrong tenant", Claims{Issuer: issuer, Subject: "sub", TenantID: object, ObjectID: object}, false},
		{"bad object", Claims{Issuer: issuer, Subject: "sub", TenantID: tenant, ObjectID: "bad"}, false},
		{"missing subject", Claims{Issuer: issuer, TenantID: tenant, ObjectID: object}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := p.Validate(&tc.claims)
			if (err == nil) != tc.valid {
				t.Fatalf("validation=%v", err)
			}
			if p.CanTrustEmail(&tc.claims) {
				t.Fatal("Entra email must not be authoritative")
			}
		})
	}
}
func TestVerifiedPolicyRequiresEmailAndVerification(t *testing.T) {
	p := Policy{Issuer: "https://example.com", IdentityPolicy: "verified_email"}
	yes := true
	for _, c := range []Claims{{Issuer: p.Issuer, Subject: "s", Email: "a@example.com"}, {Issuer: p.Issuer, Subject: "s", Email: "bad", EmailVerified: &yes}} {
		if p.Validate(&c) == nil {
			t.Fatal("invalid identity accepted")
		}
	}
}

func TestParseEmailVerification(t *testing.T) {
	for _, tc := range []struct {
		raw                   string
		present, value, valid bool
	}{
		{"", false, false, true}, {"true", true, true, true}, {"false", true, false, true}, {"null", false, false, false}, {`"true"`, false, false, false}, {"1", false, false, false},
	} {
		got, err := parseEmailVerified([]byte(tc.raw))
		if (err == nil) != tc.valid {
			t.Fatalf("%q: %v", tc.raw, err)
		}
		if err == nil && ((got != nil) != tc.present || (got != nil && *got != tc.value)) {
			t.Fatalf("%q: %v", tc.raw, got)
		}
	}
}
