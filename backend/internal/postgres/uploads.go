package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"katalog/backend/internal/application"
	"katalog/backend/internal/application/uploads"
	"katalog/backend/internal/db"
)

type Uploads struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func NewUploads(p *pgxpool.Pool) *Uploads { return &Uploads{pool: p, q: db.New(p)} }

func (s *Uploads) FindOwnedShop(ctx context.Context, ownerID, shopID uuid.UUID) (uploads.Shop, error) {
	row, err := s.q.GetShopForOwner(ctx, db.GetShopForOwnerParams{ID: shopID, OwnerID: ownerID})
	return uploads.Shop{
		ID: row.ID, Plan: string(row.Plan), Suspended: row.Status == db.ShopStatusSuspended, StorageUsed: row.StorageUsed,
	}, repoError(err)
}

func (s *Uploads) CheckAlbum(ctx context.Context, shopID, albumID uuid.UUID) error {
	_, err := s.q.GetAlbumForShop(ctx, db.GetAlbumForShopParams{ID: albumID, ShopID: shopID})
	return repoError(err)
}

func (s *Uploads) GetUpload(ctx context.Context, shopID, photoID uuid.UUID) (uploads.Photo, error) {
	row, err := s.q.GetPhotoForShop(ctx, db.GetPhotoForShopParams{ID: photoID, ShopID: shopID})
	return uploads.Photo{ID: row.ID, AlbumID: row.AlbumID, Status: string(row.Status), Deleted: row.DeletedAt.Valid}, repoError(err)
}

func (s *Uploads) FailUpload(ctx context.Context, photoID uuid.UUID, reason string) error {
	return s.q.SetPhotoFailed(ctx, db.SetPhotoFailedParams{ID: photoID, FailReason: reason})
}

func (s *Uploads) CreateUpload(ctx context.Context, shopID, albumID uuid.UUID, maxPhotos int64) (uuid.UUID, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	if err := q.LockShopForUpload(ctx, shopID.String()); err != nil {
		return uuid.Nil, fmt.Errorf("lock shop: %w", err)
	}
	count, err := q.CountShopPhotos(ctx, shopID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("count shop photos: %w", err)
	}
	if count >= maxPhotos {
		return uuid.Nil, uploads.ErrPhotoQuota
	}
	// The row accounts for zero bytes until confirmation records the actual size.
	photo, err := q.CreatePhoto(ctx, db.CreatePhotoParams{
		AlbumID: albumID, ShopID: shopID, Source: db.PhotoSourceUpload,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert photo: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}
	return photo.ID, nil
}

func (s *Uploads) ConfirmUpload(ctx context.Context, shopID uuid.UUID, photo uploads.Photo, size, maxStorage int64, slot *uploads.AlbumSlot) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	if err := q.LockAlbumForOrder(ctx, photo.AlbumID); err != nil {
		return fmt.Errorf("lock album: %w", err)
	}
	if slot.Base == nil {
		base, err := q.FirstAlbumSortOrder(ctx, photo.AlbumID)
		if err := repoError(err); err != nil && err != application.ErrNotFound {
			return fmt.Errorf("first album position: %w", err)
		}
		slot.Base = &base
	}
	pos := *slot.Base + 1 + slot.Placed
	if err := q.ShiftAlbumPhotosFrom(ctx, db.ShiftAlbumPhotosFromParams{AlbumID: photo.AlbumID, FromPos: pos}); err != nil {
		return fmt.Errorf("shift album: %w", err)
	}
	if _, err := q.SetPhotoProcessing(ctx, db.SetPhotoProcessingParams{
		ID: photo.ID, OrigSize: size, SortOrder: pos,
	}); err != nil {
		if repoError(err) == application.ErrNotFound {
			return uploads.ErrAlreadyQueued
		}
		return fmt.Errorf("set processing: %w", err)
	}
	if _, err := q.AddShopStorageWithinLimit(ctx, db.AddShopStorageWithinLimitParams{
		ID: shopID, StorageUsed: size, StorageUsed_2: maxStorage,
	}); err != nil {
		if repoError(err) == application.ErrNotFound {
			return uploads.ErrStorageQuota
		}
		return fmt.Errorf("account storage: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (s *Uploads) BeginLogoUpload(ctx context.Context, shopID, logoID uuid.UUID) error {
	return s.q.BeginShopLogoUpload(ctx, db.BeginShopLogoUploadParams{
		ID: shopID, LogoUploadID: uuid.NullUUID{UUID: logoID, Valid: true},
	})
}

func (s *Uploads) ClearLogo(ctx context.Context, shopID uuid.UUID) error {
	return s.q.SetShopLogo(ctx, db.SetShopLogoParams{ID: shopID})
}
