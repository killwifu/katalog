// Package postgres implements the application's repositories using sqlc.
package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"katalog/backend/internal/application"
	"katalog/backend/internal/db"
)

type Jobs struct {
	pool *pgxpool.Pool
	*db.Queries
}

func NewJobs(pool *pgxpool.Pool) *Jobs {
	return &Jobs{pool: pool, Queries: db.New(pool)}
}

func repoError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return application.ErrNotFound
	}
	return err
}

func projectRows[Row, Result any](rows []Row, err error, project func(Row) Result) ([]Result, error) {
	if rows == nil || err != nil {
		return nil, repoError(err)
	}
	out := make([]Result, len(rows))
	for i, row := range rows {
		out[i] = project(row)
	}
	return out, nil
}
