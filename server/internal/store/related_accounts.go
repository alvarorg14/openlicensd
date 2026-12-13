package store

import (
	"context"

	"github.com/google/uuid"
)

// RelatedAccount is an informational match; matching email does not establish ownership.
type RelatedAccount struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// ListRelatedAccounts matches account and active observed identity emails without changing either account.
func (s *Store) ListRelatedAccounts(ctx context.Context, userID uuid.UUID) ([]RelatedAccount, error) {
	rows, err := s.pool.Query(ctx, `WITH target_emails AS (
        SELECT lower(email) AS email FROM users WHERE id=$1 AND email IS NOT NULL AND email<>''
        UNION SELECT lower(email) FROM user_identities WHERE user_id=$1 AND state='active' AND email IS NOT NULL AND email<>''
    ), matched AS (
        SELECT u.id FROM users u JOIN target_emails t ON lower(u.email)=t.email WHERE u.id<>$1
        UNION SELECT i.user_id FROM user_identities i JOIN target_emails t ON lower(i.email)=t.email WHERE i.state='active' AND i.user_id<>$1
    ) SELECT u.id,u.name FROM matched m JOIN users u ON u.id=m.id ORDER BY u.name,u.id LIMIT 20`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := make([]RelatedAccount, 0)
	for rows.Next() {
		var account RelatedAccount
		if err := rows.Scan(&account.ID, &account.Name); err != nil {
			return nil, err
		}
		results = append(results, account)
	}
	return results, rows.Err()
}
