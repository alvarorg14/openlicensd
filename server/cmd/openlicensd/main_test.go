package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestLegacyMigrationRecovery(t *testing.T) {
	ctx := context.Background()
	rawURL := config.TestDatabaseURL(t)
	admin, err := pgx.Connect(ctx, rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx) //nolint:errcheck
	schema := "oidcrecovery_" + uuid.New().String()[:8]
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, `DROP SCHEMA `+pgx.Identifier{schema}.Sanitize()+` CASCADE`) //nolint:errcheck
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	st, err := store.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx) //nolint:errcheck
	hash := "$2a$10$w6lsMGg4BZVLWv0dqUXT2eUWcWhbh99FIECbPlBNeE.pu089T5E/2"
	user, err := st.CreateUser(ctx, "local@example.com", "Local", &hash, store.RoleAdmin, store.AuthProviderLocal, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, `INSERT INTO legacy_oidc_identities_pending(user_id,subject) VALUES ($1,'legacy-subject')`, user.ID); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	warnIfAdminUnavailable(ctx, st, &config.Config{}, logger)
	if !strings.Contains(logs.String(), "no potentially usable administrator authentication method") {
		t.Fatalf("missing administrative recovery warning: %s", logs.String())
	}
	logs.Reset()
	warnIfAdminUnavailable(ctx, st, &config.Config{LocalLoginEnabled: true}, logger)
	if logs.Len() != 0 {
		t.Fatalf("unexpected warning with local administrator: %s", logs.String())
	}
	cfg := &config.Config{LocalLoginEnabled: true, OIDC: config.OIDCConfig{Enabled: true}}
	if err = configureLegacyOIDC(ctx, st, cfg, logger); err != nil || cfg.OIDC.Enabled {
		t.Fatalf("local recovery: OIDC enabled=%v err=%v", cfg.OIDC.Enabled, err)
	}
	for _, field := range []string{`"reason":"legacy_issuer_required"`, `"pending_identities":1`, "OIDC authentication unavailable"} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("missing log field %q: %s", field, logs.String())
		}
	}
	cfg = &config.Config{LocalLoginEnabled: false, OIDC: config.OIDCConfig{Enabled: true}}
	if err = configureLegacyOIDC(ctx, st, cfg, logger); err == nil || !cfg.OIDC.Enabled {
		t.Fatalf("SSO-only startup should fail: enabled=%v err=%v", cfg.OIDC.Enabled, err)
	}
}
