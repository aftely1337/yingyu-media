package v2

import (
	"context"
	"database/sql"
	"errors"
)

var ErrSessionExpired = errors.New("登录已失效，请重新登录")

type ownerCheckKey struct{}

// WithOwnerCheck binds a request to its authenticated session. Offline store
// callers without an HTTP session use their own trusted owner mapping.
func WithOwnerCheck(ctx context.Context, check func(int64) (bool, error)) context.Context {
	return context.WithValue(ctx, ownerCheckKey{}, check)
}

// Recheck only after BEGIN IMMEDIATE. A concurrent deletion must acquire this
// same writer reservation before removing records or revoking the account.
func beginUserWrite(ctx context.Context, db *sql.DB, userID int64) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if check, ok := ctx.Value(ownerCheckKey{}).(func(int64) (bool, error)); ok {
		valid, err := check(userID)
		if err != nil || !valid {
			tx.Rollback()
			if err != nil {
				return nil, err
			}
			return nil, ErrSessionExpired
		}
	}
	return tx, nil
}

func execUserWrite(ctx context.Context, db *sql.DB, userID int64, query string, args ...any) (sql.Result, error) {
	tx, err := beginUserWrite(ctx, db, userID)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}
