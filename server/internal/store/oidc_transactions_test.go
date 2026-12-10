package store_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alvarorg14/openlicensd/server/internal/store"
	"github.com/google/uuid"
)

func TestOIDCTransactionBindingExpiryAndConsumption(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	hash := uuid.NewString()
	tx := store.OIDCTransaction{BindingHash: "browser", ProviderID: "google", Issuer: "https://issuer.example", ClientID: "client", RedirectURL: "https://app.example/callback", Payload: []byte("ciphertext"), ExpiresAt: time.Now().Add(time.Minute)}
	if err := st.CreateOIDCTransaction(ctx, hash, tx); err != nil {
		t.Fatal(err)
	}
	gotConfirmation, err := st.ConsumeOIDCLinkConfirmation(ctx, hash, "browser", "google", tx.Issuer, tx.ClientID, tx.RedirectURL)
	if err != nil || gotConfirmation != nil {
		t.Fatalf("login transaction accepted as confirmation: %+v %v", gotConfirmation, err)
	}
	for _, args := range [][5]string{{"wrong", "google", tx.Issuer, tx.ClientID, tx.RedirectURL}, {"browser", "other", tx.Issuer, tx.ClientID, tx.RedirectURL}, {"browser", "google", tx.Issuer, "other", tx.RedirectURL}, {"browser", "google", tx.Issuer, tx.ClientID, "https://other.example/callback"}} {
		got, err := st.ConsumeOIDCTransaction(ctx, hash, args[0], args[1], args[2], args[3], args[4])
		if err != nil || got != nil {
			t.Fatalf("mismatch accepted: %+v %v", got, err)
		}
	}
	const workers = 6
	var wg sync.WaitGroup
	results := make(chan *store.OIDCTransaction, workers)
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := st.ConsumeOIDCTransaction(ctx, hash, "browser", "google", tx.Issuer, tx.ClientID, tx.RedirectURL)
			results <- got
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	count := 0
	for got := range results {
		if got != nil {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("consumed %d times", count)
	}
	expired := uuid.NewString()
	tx.ExpiresAt = time.Now().Add(-time.Minute)
	if err := st.CreateOIDCTransaction(ctx, expired, tx); err != nil {
		t.Fatal(err)
	}
	got, err := st.ConsumeOIDCTransaction(ctx, expired, "browser", "google", tx.Issuer, tx.ClientID, tx.RedirectURL)
	if err != nil || got != nil {
		t.Fatalf("expired transaction accepted: %+v %v", got, err)
	}
	if _, err = st.DeleteExpiredOIDCTransactions(ctx); err != nil {
		t.Fatal(err)
	}
	confirmationHash := uuid.NewString()
	tx.Purpose = "link_confirm"
	tx.ExpiresAt = time.Now().Add(time.Minute)
	if err := st.CreateOIDCTransaction(ctx, confirmationHash, tx); err != nil {
		t.Fatal(err)
	}
	got, err = st.ConsumeOIDCTransaction(ctx, confirmationHash, "browser", "google", tx.Issuer, tx.ClientID, tx.RedirectURL)
	if err != nil || got != nil {
		t.Fatalf("confirmation accepted as login: %+v %v", got, err)
	}
	got, err = st.ConsumeOIDCLinkConfirmation(ctx, confirmationHash, "browser", "google", tx.Issuer, tx.ClientID, tx.RedirectURL)
	if err != nil || got == nil || got.Purpose != "link_confirm" {
		t.Fatalf("confirmation not consumed: %+v %v", got, err)
	}
}

func TestOIDCCleanupBoundedAndConcurrent(t *testing.T) {
	ctx := context.Background()
	st, conn := isolatedRecoveryStore(t)
	_, err := conn.Exec(ctx, `INSERT INTO oidc_auth_transactions(state_hash,binding_hash,provider_id,issuer,client_id,redirect_url,payload,expires_at,purpose) SELECT 'expired-'||n,'binding','provider','issuer','client','redirect',decode('00','hex'),NOW()-interval '1 minute','login' FROM generate_series(1,1500) n`)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.CreateOIDCTransaction(ctx, "live", store.OIDCTransaction{BindingHash: "binding", ProviderID: "provider", Issuer: "issuer", ClientID: "client", RedirectURL: "redirect", Payload: []byte("x"), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		count int64
		err   error
	}
	results := make(chan outcome, 2)
	for range 2 {
		go func() { count, err := st.DeleteExpiredOIDCTransactions(ctx); results <- outcome{count, err} }()
	}
	var total int64
	for range 2 {
		result := <-results
		if result.err != nil || result.count > store.OIDCTransactionCleanupBatchSize {
			t.Fatalf("cleanup=%+v", result)
		}
		total += result.count
	}
	if total != 1500 {
		t.Fatalf("deleted=%d want 1500", total)
	}
	live, err := st.ConsumeOIDCTransaction(ctx, "live", "binding", "provider", "issuer", "client", "redirect")
	if err != nil || live == nil {
		t.Fatalf("live=%+v err=%v", live, err)
	}
}
