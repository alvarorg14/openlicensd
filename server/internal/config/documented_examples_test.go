package config_test

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/config"
)

// The same source files are included in the published provider guides.
func TestDocumentedOIDCEnvironmentExamples(t *testing.T) {
	examples := []struct {
		file      string
		providers int
	}{
		{"local.env.example", 0}, {"google.env.example", 1}, {"entra.env.example", 1},
		{"generic.env.example", 1}, {"multiple-providers.env.example", 2}, {"legacy-migration.env.example", 0},
	}
	for _, example := range examples {
		t.Run(example.file, func(t *testing.T) {
			for _, item := range os.Environ() {
				key, _, _ := strings.Cut(item, "=")
				if strings.HasPrefix(key, "OPENLICENSD_OIDC_") {
					t.Setenv(key, "")
				}
			}
			setRequiredDatabaseEnv(t)
			t.Setenv("OPENLICENSD_LOCAL_LOGIN_ENABLED", "true")
			file, err := os.Open(filepath.Join("..", "..", "..", "examples", "oidc", example.file))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close() //nolint:errcheck
			scanner := bufio.NewScanner(file)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				key, value, ok := strings.Cut(line, "=")
				if !ok || !strings.HasPrefix(key, "OPENLICENSD_") {
					t.Fatalf("invalid example line %q", line)
				}
				t.Setenv(key, value)
			}
			if err := scanner.Err(); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("example rejected by configuration parser: %v", err)
			}
			if got := len(cfg.OIDC.EffectiveProviders()); got != example.providers {
				t.Fatalf("providers=%d want %d", got, example.providers)
			}
			for _, provider := range cfg.OIDC.EffectiveProviders() {
				prefix := "OPENLICENSD_OIDC_" + strings.ToUpper(provider.ID) + "_"
				for suffix, actual := range map[string]string{
					"NAME": provider.ProviderName, "TYPE": provider.ProviderType,
					"ISSUER_URL": provider.IssuerURL, "CLIENT_ID": provider.ClientID,
					"CLIENT_SECRET": provider.ClientSecret, "REDIRECT_URL": provider.RedirectURL,
					"TENANT_ID": provider.TenantID, "IDENTITY_POLICY": provider.IdentityPolicy,
					"EMAIL_AUTHORITY": provider.EmailAuthority,
				} {
					if expected := os.Getenv(prefix + suffix); expected != "" && expected != actual {
						t.Errorf("%s%s was not parsed as documented", prefix, suffix)
					}
				}
			}
			if example.file == "legacy-migration.env.example" && cfg.OIDC.LegacyIssuer != "https://accounts.google.com" {
				t.Fatal("historical issuer was not parsed")
			}
		})
	}
}
