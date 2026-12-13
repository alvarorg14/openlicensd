package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type OIDCTransaction struct {
	BindingHash, ProviderID, Issuer, ClientID, RedirectURL, Purpose string
	Payload                                                         []byte
	ExpiresAt                                                       time.Time
}

func (s *Store) CreateOIDCTransaction(ctx context.Context, hash string, tx OIDCTransaction) error {
	if tx.Purpose == "" {
		tx.Purpose = "login"
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO oidc_auth_transactions (state_hash,binding_hash,provider_id,issuer,client_id,redirect_url,payload,expires_at,purpose) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, hash, tx.BindingHash, tx.ProviderID, tx.Issuer, tx.ClientID, tx.RedirectURL, tx.Payload, tx.ExpiresAt, tx.Purpose)
	return err
}

// ConsumeOIDCTransaction atomically deletes a matching, unexpired transaction.
func (s *Store) ConsumeOIDCTransaction(ctx context.Context, hash, bindingHash, providerID, issuer, clientID, redirectURL string) (*OIDCTransaction, error) {
	return s.consumeOIDCTransaction(ctx, hash, bindingHash, providerID, issuer, clientID, redirectURL, []string{"login", "link", "reauth"})
}

// ConsumeOIDCLinkConfirmation consumes only a link confirmation, never a login transaction.
func (s *Store) ConsumeOIDCLinkConfirmation(ctx context.Context, hash, bindingHash, providerID, issuer, clientID, redirectURL string) (*OIDCTransaction, error) {
	return s.consumeOIDCTransaction(ctx, hash, bindingHash, providerID, issuer, clientID, redirectURL, []string{"link_confirm"})
}

// PeekOIDCLinkConfirmation reads a bound pending confirmation without consuming it.
func (s *Store) PeekOIDCLinkConfirmation(ctx context.Context, hash, bindingHash, providerID, issuer, clientID, redirectURL string) (*OIDCTransaction, error) {
	var t OIDCTransaction
	err := s.pool.QueryRow(ctx, `SELECT provider_id,issuer,client_id,redirect_url,payload,expires_at,purpose FROM oidc_auth_transactions WHERE state_hash=$1 AND binding_hash=$2 AND provider_id=$3 AND issuer=$4 AND client_id=$5 AND redirect_url=$6 AND expires_at>NOW() AND purpose='link_confirm'`, hash, bindingHash, providerID, issuer, clientID, redirectURL).Scan(&t.ProviderID, &t.Issuer, &t.ClientID, &t.RedirectURL, &t.Payload, &t.ExpiresAt, &t.Purpose)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &t, err
}

func (s *Store) consumeOIDCTransaction(ctx context.Context, hash, bindingHash, providerID, issuer, clientID, redirectURL string, purposes []string) (*OIDCTransaction, error) {
	var t OIDCTransaction
	err := s.pool.QueryRow(ctx, `DELETE FROM oidc_auth_transactions WHERE state_hash=$1 AND binding_hash=$2 AND provider_id=$3 AND issuer=$4 AND client_id=$5 AND redirect_url=$6 AND expires_at>NOW() AND purpose=ANY($7) RETURNING provider_id,issuer,client_id,redirect_url,payload,expires_at,purpose`, hash, bindingHash, providerID, issuer, clientID, redirectURL, purposes).Scan(&t.ProviderID, &t.Issuer, &t.ClientID, &t.RedirectURL, &t.Payload, &t.ExpiresAt, &t.Purpose)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

const OIDCTransactionCleanupBatchSize = 1000

func (s *Store) DeleteExpiredOIDCTransactions(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `WITH expired AS (SELECT state_hash FROM oidc_auth_transactions WHERE expires_at<=NOW() ORDER BY expires_at LIMIT $1 FOR UPDATE SKIP LOCKED) DELETE FROM oidc_auth_transactions t USING expired WHERE t.state_hash=expired.state_hash`, OIDCTransactionCleanupBatchSize)
	return tag.RowsAffected(), err
}
