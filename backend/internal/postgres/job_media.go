package postgres

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"katalog/backend/internal/application/jobs"
	"katalog/backend/internal/db"
)

func (s *Jobs) GetPhoto(ctx context.Context, id uuid.UUID) (jobs.Photo, error) {
	row, err := s.Queries.GetPhoto(ctx, id)
	return jobs.Photo{
		ID: row.ID, ShopID: row.ShopID, AlbumID: row.AlbumID,
		Status: string(row.Status), OrigSize: row.OrigSize, DrvSize: row.DrvSize,
	}, repoError(err)
}

func (s *Jobs) GetShopByID(ctx context.Context, id uuid.UUID) (jobs.Shop, error) {
	row, err := s.Queries.GetShopByID(ctx, id)
	return jobs.Shop{
		ID: row.ID, OwnerID: row.OwnerID, Name: row.Name, Slug: row.Slug,
		Settings: row.Settings, LogoID: row.LogoID, LogoUploadID: row.LogoUploadID,
	}, repoError(err)
}

func (s *Jobs) MarkPhotoReady(ctx context.Context, photo jobs.Photo, dimensions jobs.Dimensions, drvBytes int64) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.WithTx(tx)

	if err := q.LockAlbumForOrder(ctx, photo.AlbumID); err != nil {
		return false, fmt.Errorf("lock album: %w", err)
	}
	n, err := q.SetPhotoReady(ctx, db.SetPhotoReadyParams{
		ID: photo.ID, Width: dimensions.Width, Height: dimensions.Height,
		Phash: pgtype.Int8{Int64: dimensions.PHash, Valid: true}, DrvSize: drvBytes,
	})
	if err != nil {
		return false, fmt.Errorf("mark photo ready: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	if err := q.AddShopStorageUsed(ctx, db.AddShopStorageUsedParams{ID: photo.ShopID, StorageUsed: drvBytes}); err != nil {
		return false, fmt.Errorf("account derivative bytes: %w", err)
	}
	if err := q.RecountAlbumPhotos(ctx, photo.AlbumID); err != nil {
		return false, fmt.Errorf("recount album photos: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit photo ready: %w", err)
	}
	return true, nil
}

func (s *Jobs) MarkPhotoFailed(ctx context.Context, photo jobs.Photo, reason string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.WithTx(tx)
	released, err := q.FailPhotoReleaseOrig(ctx, db.FailPhotoReleaseOrigParams{ID: photo.ID, FailReason: reason})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // already out of processing
	}
	if err != nil {
		return false, fmt.Errorf("fail photo: %w", err)
	}
	if released > 0 {
		if err := q.AddShopStorageUsed(ctx, db.AddShopStorageUsedParams{ID: photo.ShopID, StorageUsed: -released}); err != nil {
			return false, fmt.Errorf("release original bytes: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return true, nil
}

func (s *Jobs) ApplyShopLogoUpload(ctx context.Context, shopID, logoID uuid.UUID) (int64, error) {
	return s.Queries.ApplyShopLogoUpload(ctx, db.ApplyShopLogoUploadParams{
		ID: shopID, LogoID: uuid.NullUUID{UUID: logoID, Valid: true},
	})
}

func (s *Jobs) CheckPhotoForShop(ctx context.Context, shopID, photoID uuid.UUID) error {
	_, err := s.GetPhotoForShop(ctx, db.GetPhotoForShopParams{ID: photoID, ShopID: shopID})
	return repoError(err)
}

func (s *Jobs) WithAlbumRewatermarkLock(ctx context.Context, albumID uuid.UUID, run func() error) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire conn: %w", err)
	}
	defer conn.Release()
	lockKey := int64(binary.BigEndian.Uint64(albumID[:8]))
	q := db.New(conn)
	if err := q.LockAlbumRewatermarkSession(ctx, lockKey); err != nil {
		return fmt.Errorf("lock album: %w", err)
	}
	defer func() { _ = q.UnlockAlbumRewatermarkSession(context.Background(), lockKey) }()
	return run()
}

func (s *Jobs) ListReadyAlbumPhotoRefs(ctx context.Context, albumID uuid.UUID) ([]jobs.PhotoRef, error) {
	rows, err := s.Queries.ListReadyAlbumPhotoRefs(ctx, albumID)
	return projectRows(rows, err, func(row db.ListReadyAlbumPhotoRefsRow) jobs.PhotoRef { return jobs.PhotoRef(row) })
}

func (s *Jobs) ListReadyPhotoRefs(ctx context.Context) ([]jobs.PhotoRef, error) {
	rows, err := s.Queries.ListReadyPhotoRefs(ctx)
	return projectRows(rows, err, func(row db.ListReadyPhotoRefsRow) jobs.PhotoRef { return jobs.PhotoRef(row) })
}

func (s *Jobs) AdjustPhotoDrvSize(ctx context.Context, id uuid.UUID, delta int64) error {
	return s.Queries.AdjustPhotoDrvSize(ctx, db.AdjustPhotoDrvSizeParams{ID: id, Delta: delta})
}

func (s *Jobs) AddShopStorageUsed(ctx context.Context, shopID uuid.UUID, delta int64) error {
	return s.Queries.AddShopStorageUsed(ctx, db.AddShopStorageUsedParams{ID: shopID, StorageUsed: delta})
}

func (s *Jobs) DeleteStaleUploads(ctx context.Context, hours int32) ([]jobs.PhotoRef, error) {
	rows, err := s.Queries.DeleteStaleUploads(ctx, hours)
	return projectRows(rows, err, func(row db.DeleteStaleUploadsRow) jobs.PhotoRef { return jobs.PhotoRef(row) })
}

func (s *Jobs) PurgeExpiredTrash(ctx context.Context, days int32) ([]jobs.ExpiredPhoto, error) {
	rows, err := s.Queries.PurgeExpiredTrash(ctx, days)
	return projectRows(rows, err, func(row db.PurgeExpiredTrashRow) jobs.ExpiredPhoto { return jobs.ExpiredPhoto(row) })
}
