package store

import (
	"context"
	"fmt"
	"net/mail"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// RecoverAdmin creates a new, explicitly named recovery account and records the
// operator action in the same transaction. It never modifies an existing user.
func (s *Store) RecoverAdmin(ctx context.Context, email, name, passwordHash string) (*User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Name != "" || address.Address != email || name == "" {
		return nil, fmt.Errorf("recovery requires a valid email address and nonempty name")
	}
	if _, err := bcrypt.Cost([]byte(passwordHash)); err != nil {
		return nil, fmt.Errorf("invalid recovery password hash")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, bootstrapLockID); err != nil {
		return nil, err
	}
	user, err := scanUser(tx.QueryRow(ctx, `INSERT INTO users (email,name,password_hash,role,auth_provider) VALUES ($1,$2,$3,'admin','local') RETURNING `+userColumns, email, name, passwordHash))
	if err != nil {
		return nil, mapInsertError(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events (action,resource_type,resource_id,actor_name,actor_role,auth_method,request_method,request_path,response_status) VALUES ('admin.recover','user',$1,'offline operator','admin','operator','CLI','admin recover',201)`, user.ID)
	if err != nil {
		return nil, fmt.Errorf("record recovery audit event: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return user, nil
}
