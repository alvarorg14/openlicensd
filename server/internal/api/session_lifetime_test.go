package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/jackc/pgx/v5"
)

func TestSessionRenewalCookiesRespectAbsoluteExpiry(t *testing.T) {
	env := setupTestEnv(t)
	cookies := login(t, env.Handler, env.Email, env.Password)
	sessionCookie := findCookie(cookies, auth.SessionCookieName)
	if sessionCookie == nil {
		t.Fatal("missing session cookie")
	}
	hash := sha256.Sum256([]byte(sessionCookie.Value))
	conn, err := pgx.Connect(context.Background(), config.TestDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background()) //nolint:errcheck
	_, err = conn.Exec(context.Background(), `UPDATE sessions SET last_seen_at=NOW()-INTERVAL '10 minutes', absolute_expires_at=NOW()+INTERVAL '30 seconds', expires_at=NOW()+INTERVAL '30 seconds' WHERE token_hash=$1`, hex.EncodeToString(hash[:]))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	env.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	for _, name := range []string{auth.SessionCookieName, auth.CSRFCookieName} {
		cookie := findCookie(rec.Result().Cookies(), name)
		if cookie == nil || cookie.MaxAge < 1 || cookie.MaxAge > 30 {
			t.Fatalf("renewed %s cookie=%+v", name, cookie)
		}
	}
	sess, err := env.Store.GetSessionByTokenHash(context.Background(), hex.EncodeToString(hash[:]))
	if err != nil || sess == nil || sess.ExpiresAt.After(sess.AbsoluteExpiresAt) {
		t.Fatalf("session=%+v err=%v", sess, err)
	}
	_, err = conn.Exec(context.Background(), `UPDATE sessions SET absolute_expires_at=NOW()-INTERVAL '1 second' WHERE token_hash=$1`, hex.EncodeToString(hash[:]))
	if err != nil {
		t.Fatal(err)
	}
	expired := httptest.NewRecorder()
	env.Handler.ServeHTTP(expired, req)
	if expired.Code != http.StatusUnauthorized {
		t.Fatalf("expired status=%d", expired.Code)
	}
}
