package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/api"
	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"
)

// TestMigratedIdentityLogin exercises the released schema, current migrations,
// and signed OIDC login using both the legacy and named provider routes.
func TestMigratedIdentityLogin(t *testing.T) {
	idp := newMockOIDCProviderWithTLS(t, "legacy-client", true)
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, idp.server.Client())
	admin, err := pgx.Connect(ctx, config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx) //nolint:errcheck
	schema := "oidclogin_" + uuid.NewString()[:8]
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, `DROP SCHEMA `+pgx.Identifier{schema}.Sanitize()+` CASCADE`) //nolint:errcheck
	dbURL, err := url.Parse(config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	query := dbURL.Query()
	query.Set("search_path", schema)
	dbURL.RawQuery = query.Encode()
	conn, err := pgx.Connect(ctx, dbURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx) //nolint:errcheck
	if _, err = conn.Exec(ctx, `CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("../store/migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	for _, file := range files {
		name := filepath.Base(file)
		if strings.Compare(name, "016_") >= 0 {
			break
		}
		content, readErr := os.ReadFile(file)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = conn.Exec(ctx, string(content)); err != nil {
			t.Fatalf("apply legacy migration %s: %v", name, err)
		}
		if _, err = conn.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES ($1)`, name); err != nil {
			t.Fatal(err)
		}
	}
	users := []struct {
		name, email, subject string
		id                   uuid.UUID
		role                 store.Role
	}{
		{"administrator", "admin-migrated@example.com", "admin-" + uuid.NewString(), uuid.New(), store.RoleAdmin},
		{"operator", "operator-migrated@example.com", "operator-" + uuid.NewString(), uuid.New(), store.RoleOperator},
	}
	for _, user := range users {
		if _, err = conn.Exec(ctx, `INSERT INTO users (id,email,name,role,auth_provider,external_id) VALUES ($1,$2,'Migrated',$3,'oidc',$4)`, user.id, user.email, user.role, user.subject); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.New(ctx, dbURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if count, err := st.MigrateLegacyOIDC(ctx, idp.issuer); err != nil || count != int64(len(users)) {
		t.Fatalf("legacy backfill: count=%d err=%v", count, err)
	}
	if count, err := st.MigrateLegacyOIDC(ctx, ""); err != nil || count != 0 {
		t.Fatalf("backfill after removing issuer: count=%d err=%v", count, err)
	}
	for _, named := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "named"}[named], func(t *testing.T) {
			loginPath, callbackPath := "/api/v1/auth/oidc/login", "/api/v1/auth/oidc/callback"
			if named {
				loginPath, callbackPath = "/api/v1/auth/oidc/google/login", "/api/v1/auth/oidc/google/callback"
			}
			provider := config.OIDCConfig{Enabled: true, AutoProvision: true, IdentityPolicy: "verified_email", EmailAuthority: "none", IssuerURL: idp.issuer, ClientID: idp.clientID, ClientSecret: "secret", RedirectURL: "http://example.com" + callbackPath, Scopes: []string{"openid", "email"}, DefaultRole: "viewer", ProviderName: "Test"}
			cfg := &config.Config{DatabaseURL: dbURL.String(), SessionTTLHours: 24, LocalLoginEnabled: true, OIDC: provider}
			if named {
				provider.ID = "google"
				cfg.OIDC = config.OIDCConfig{Enabled: true, Providers: []config.OIDCConfig{provider}}
			}
			server, err := api.New(ctx, cfg, st, testLogger())
			if err != nil {
				t.Fatal(err)
			}
			handler := server.Router(nil)
			for _, expected := range users {
				t.Run(expected.name, func(t *testing.T) {
					login := httptest.NewRecorder()
					handler.ServeHTTP(login, httptest.NewRequest(http.MethodGet, loginPath, nil))
					state, nonce, _ := oidcLoginParams(t, login)
					idp.setPending("test-code", nonce, expected.subject, expected.email, "Migrated", "")
					request := httptest.NewRequest(http.MethodGet, callbackPath+"?code=test-code&state="+url.QueryEscape(state), nil).WithContext(ctx)
					for _, cookie := range login.Result().Cookies() {
						request.AddCookie(cookie)
					}
					response := httptest.NewRecorder()
					handler.ServeHTTP(response, request)
					if response.Header().Get("Location") != "/licenses" {
						t.Fatalf("login failed: status=%d location=%q", response.Code, response.Header().Get("Location"))
					}
					cookie := findCookie(response.Result().Cookies(), auth.SessionCookieName)
					if cookie == nil {
						t.Fatal("session cookie missing")
					}
					hash := sha256.Sum256([]byte(cookie.Value))
					session, err := st.GetSessionByTokenHash(ctx, hex.EncodeToString(hash[:]))
					if err != nil || session == nil || session.UserID != expected.id || session.UserIdentityID == nil {
						t.Fatalf("session=%+v err=%v", session, err)
					}
					identity, err := st.GetIdentityByIssuerAndSubject(ctx, idp.issuer, expected.subject)
					if err != nil || identity == nil || identity.ID != *session.UserIdentityID {
						t.Fatalf("migrated identity=%+v err=%v", identity, err)
					}
					user, err := st.GetUserByID(ctx, expected.id)
					if err != nil || user == nil || user.Role != expected.role {
						t.Fatalf("user=%+v err=%v", user, err)
					}
				})
			}
		})
	}
}
