package oidc

import "testing"

func TestGoogleEmailAuthority(t *testing.T) {
	tests := []struct {
		issuer, email, domain string
		want                  bool
	}{
		{"https://accounts.google.com", "person@gmail.com", "", true},
		{"https://accounts.google.com", "person@example.com", "example.com", true},
		{"https://accounts.google.com", "person@example.com", "other.com", false},
		{"https://accounts.google.com", "person@example.com", "", false},
		{"https://other.example", "person@gmail.com", "", false},
		{"https://accounts.google.com", "bad@@gmail.com", "", false},
	}
	for _, tt := range tests {
		if got := googleEmailAuthority(tt.issuer, tt.email, tt.domain); got != tt.want {
			t.Errorf("authority(%q,%q,%q)=%v", tt.issuer, tt.email, tt.domain, got)
		}
	}
}
