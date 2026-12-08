package main

import (
	"bytes"
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestRecoveryRequiresExplicitSafeInput(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		password string
	}{
		{"missing email", []string{"--password-stdin"}, "secret-password\n"},
		{"missing stdin flag", []string{"--email", "admin@example.com"}, "secret-password\n"},
		{"short password", []string{"--email", "admin@example.com", "--password-stdin"}, "short\n"},
		{"multiple lines", []string{"--email", "admin@example.com", "--password-stdin"}, "secret-password\nother\n"},
		{"password argument", []string{"--email", "admin@example.com", "--password-stdin", "secret-password"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			err := runRecovery(context.Background(), tc.args, strings.NewReader(tc.password), &output)
			if err == nil {
				t.Fatal("invalid recovery input accepted")
			}
			if strings.Contains(output.String(), "secret-password") || strings.Contains(err.Error(), "secret-password") {
				t.Fatal("secret appeared in output")
			}
		})
	}
}

func TestRecoveryCommandCreatesAuditedAccountWithInvalidOIDCConfig(t *testing.T) {
	ctx := context.Background()
	raw := config.TestDatabaseURL(t)
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx) //nolint:errcheck
	schema := "command_recovery_" + uuid.NewString()[:8]
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, `DROP SCHEMA `+pgx.Identifier{schema}.Sanitize()+` CASCADE`) //nolint:errcheck
	password, _ := parsed.User.Password()
	for key, value := range map[string]string{
		"OPENLICENSD_DATABASE_HOST": parsed.Hostname(), "OPENLICENSD_DATABASE_PORT": parsed.Port(), "OPENLICENSD_DATABASE_USER": parsed.User.Username(), "OPENLICENSD_DATABASE_PASSWORD": password, "OPENLICENSD_DATABASE_NAME": strings.TrimPrefix(parsed.Path, "/"), "OPENLICENSD_DATABASE_SSLMODE": "disable", "OPENLICENSD_DATABASE_OPTIONS": "options='-c search_path=" + schema + "'", "OPENLICENSD_OIDC_ENABLED": "true", "OPENLICENSD_OIDC_ISSUER_URL": "not-a-valid-issuer",
	} {
		t.Setenv(key, value)
	}
	var output bytes.Buffer
	if err = runRecovery(ctx, []string{"--email", "recovery@example.com", "--password-stdin"}, strings.NewReader("recovery-password\n"), &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "recovery-password") {
		t.Fatal("password appeared in output")
	}
	var role, method string
	err = admin.QueryRow(ctx, `SELECT u.role,a.auth_method FROM `+pgx.Identifier{schema, "users"}.Sanitize()+` u JOIN `+pgx.Identifier{schema, "audit_events"}.Sanitize()+` a ON a.resource_id=u.id WHERE u.email='recovery@example.com'`).Scan(&role, &method)
	if err != nil || role != "admin" || method != "operator" {
		t.Fatalf("role=%q method=%q err=%v", role, method, err)
	}
}
