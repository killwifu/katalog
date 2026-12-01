package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"katalog/backend/internal/db"
)

// VerifySeedEmail is used by the local demo command after API registration.
func VerifySeedEmail(ctx context.Context, dsn, email string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	return db.New(conn).VerifySeedEmail(ctx, email)
}
