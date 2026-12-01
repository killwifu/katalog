package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/db"
)

type Catalog struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewCatalog(pool *pgxpool.Pool) *Catalog { return &Catalog{pool: pool, q: db.New(pool)} }

func catalogError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return errors.Join(catalog.ErrDuplicate, err)
	}
	return repoError(err)
}

// Separate statements take fresh snapshots after acquiring the shop's order
// lock so concurrent inserts see their predecessors' sort positions.
func (s *Catalog) withOrderLock(ctx context.Context, shopID uuid.UUID, run func(q *db.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)
	if err := q.LockShopForUpload(ctx, "order:"+shopID.String()); err != nil {
		return fmt.Errorf("lock order: %w", err)
	}
	if err := run(q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
