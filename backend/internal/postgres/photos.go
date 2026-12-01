package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/db"
)

func projectPhoto(row db.Photo) catalog.Photo {
	return catalog.Photo{
		ID: row.ID, ShopID: row.ShopID, AlbumID: row.AlbumID, Status: string(row.Status),
		Caption: row.Caption, Width: row.Width, Height: row.Height, SortOrder: row.SortOrder,
		FailReason: row.FailReason, OrigSize: row.OrigSize,
		CreatedAt: optionalTime(row.CreatedAt), DeletedAt: optionalTime(row.DeletedAt),
	}
}

func (s *Catalog) GetPhoto(ctx context.Context, id uuid.UUID) (catalog.Photo, error) {
	row, err := s.q.GetPhoto(ctx, id)
	return projectPhoto(row), repoError(err)
}

func (s *Catalog) FindPhotoOwnerShop(ctx context.Context, shopID, ownerID uuid.UUID) (catalog.ShopRef, error) {
	row, err := s.q.GetShopForOwner(ctx, db.GetShopForOwnerParams{ID: shopID, OwnerID: ownerID})
	return catalog.ShopRef{ID: row.ID, Slug: row.Slug}, repoError(err)
}

func (s *Catalog) CountAlbumPhotos(ctx context.Context, shopID, albumID uuid.UUID) (int64, error) {
	return s.q.CountPhotosByAlbum(ctx, db.CountPhotosByAlbumParams{ShopID: shopID, AlbumID: albumID})
}

func (s *Catalog) ListAlbumPhotos(ctx context.Context, shopID, albumID uuid.UUID, limit, offset int32) ([]catalog.Photo, error) {
	rows, err := s.q.ListPhotosByAlbum(ctx, db.ListPhotosByAlbumParams{ShopID: shopID, AlbumID: albumID, Limit: limit, Offset: offset})
	return projectRows(rows, err, projectPhoto)
}

func (s *Catalog) UpdatePhotoCaption(ctx context.Context, shopID, id uuid.UUID, caption string) (catalog.Photo, error) {
	row, err := s.q.UpdatePhotoCaption(ctx, db.UpdatePhotoCaptionParams{ID: id, ShopID: shopID, Caption: caption})
	return projectPhoto(row), err
}

func (s *Catalog) FlagPhoto(ctx context.Context, id uuid.UUID) error {
	return s.q.SetPhotoFlagged(ctx, db.SetPhotoFlaggedParams{ID: id, Flagged: true})
}

func (s *Catalog) CancelUpload(ctx context.Context, shopID, id uuid.UUID) (bool, error) {
	n, err := s.q.DeleteUploadingPhoto(ctx, db.DeleteUploadingPhotoParams{ID: id, ShopID: shopID})
	return n > 0, err
}

func (s *Catalog) TrashPhoto(ctx context.Context, shopID, id uuid.UUID) (bool, error) {
	n, err := s.q.SoftDeletePhoto(ctx, db.SoftDeletePhotoParams{ID: id, ShopID: shopID})
	return n > 0, err
}

func (s *Catalog) RecountAlbumPhotos(ctx context.Context, albumID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)
	if err := q.LockAlbumForOrder(ctx, albumID); err != nil {
		return fmt.Errorf("lock album: %w", err)
	}
	if err := q.RecountAlbumPhotos(ctx, albumID); err != nil {
		return fmt.Errorf("recount: %w", err)
	}
	return tx.Commit(ctx)
}

func (s *Catalog) SetPhotoOrder(ctx context.Context, shopID, albumID uuid.UUID, ids []uuid.UUID) error {
	_, err := s.q.SetPhotoOrder(ctx, db.SetPhotoOrderParams{ShopID: shopID, AlbumID: albumID, Column3: ids})
	return err
}
