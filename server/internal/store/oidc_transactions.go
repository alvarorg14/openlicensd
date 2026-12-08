package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type OIDCTransaction struct {
	BindingHash, ProviderID, Issuer, ClientID, RedirectURL string
	Payload                                                []byte
	ExpiresAt                                              time.Time
}

func (s *Store) CreateOIDCTransaction(ctx context.Context, hash string, tx OIDCTransaction) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO oidc_auth_transactions (state_hash,binding_hash,provider_id,issuer,client_id,redirect_url,payload,expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, hash, tx.BindingHash, tx.ProviderID, tx.Issuer, tx.ClientID, tx.RedirectURL, tx.Payload, tx.ExpiresAt)
	return err
}

// ConsumeOIDCTransaction atomically deletes a matching, unexpired transaction.
func (s *Store) ConsumeOIDCTransaction(ctx context.Context, hash, bindingHash, providerID, issuer, clientID, redirectURL string) (*OIDCTransaction, error) {
	var t OIDCTransaction
	err := s.pool.QueryRow(ctx, `DELETE FROM oidc_auth_transactions WHERE state_hash=$1 AND binding_hash=$2 AND provider_id=$3 AND issuer=$4 AND client_id=$5 AND redirect_url=$6 AND expires_at>NOW() RETURNING provider_id,issuer,client_id,redirect_url,payload,expires_at`, hash, bindingHash, providerID, issuer, clientID, redirectURL).Scan(&t.ProviderID, &t.Issuer, &t.ClientID, &t.RedirectURL, &t.Payload, &t.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}
func (s *Store) DeleteExpiredOIDCTransactions(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM oidc_auth_transactions WHERE expires_at<=NOW()`)
	return tag.RowsAffected(), err
}
