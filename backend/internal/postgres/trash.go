package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/db"
)

func (s *Catalog) ListDeletedPhotos(ctx context.Context, shopID uuid.UUID, limit, offset int32) ([]catalog.DeletedPhoto, error) {
	rows, err := s.q.ListDeletedPhotos(ctx, db.ListDeletedPhotosParams{ShopID: shopID, Limit: limit, Offset: offset})
	return projectRows(rows, err, func(row db.ListDeletedPhotosRow) catalog.DeletedPhoto {
		return catalog.DeletedPhoto{Photo: projectPhoto(row.Photo), AlbumTitle: row.AlbumTitle, Bytes: row.Bytes}
	})
}

func (s *Catalog) CountDeletedPhotos(ctx context.Context, shopID uuid.UUID) (int64, error) {
	return s.q.CountDeletedPhotos(ctx, shopID)
}

func (s *Catalog) TrashUsage(ctx context.Context, shopID uuid.UUID) (catalog.TrashUsage, error) {
	row, err := s.q.TrashUsage(ctx, shopID)
	return catalog.TrashUsage(row), err
}

func (s *Catalog) ListDeletedAlbums(ctx context.Context, shopID uuid.UUID) ([]catalog.DeletedAlbum, error) {
	rows, err := s.q.ListDeletedAlbums(ctx, shopID)
	return projectRows(rows, err, func(row db.ListDeletedAlbumsRow) catalog.DeletedAlbum {
		return catalog.DeletedAlbum{Album: ProjectAlbum(row.Album), Photos: row.TreePhotos, Bytes: row.TreeBytes}
	})
}

func (s *Catalog) FirstReadyDeletedAlbumPhoto(ctx context.Context, albumID uuid.UUID) (uuid.UUID, error) {
	return s.q.FirstAlbumPhotoAny(ctx, albumID)
}

func (s *Catalog) RestorePhoto(ctx context.Context, shopID, id uuid.UUID) (catalog.Photo, error) {
	row, err := s.q.RestorePhoto(ctx, db.RestorePhotoParams{ShopID: shopID, ID: id})
	return projectPhoto(row), repoError(err)
}

func (s *Catalog) PurgePhoto(ctx context.Context, shopID, id uuid.UUID) (catalog.PurgedPhoto, error) {
	row, err := s.q.PurgePhoto(ctx, db.PurgePhotoParams{ShopID: shopID, ID: id})
	return catalog.PurgedPhoto{ID: row.ID, Bytes: row.Bytes}, repoError(err)
}

func (s *Catalog) GetDeletedAlbum(ctx context.Context, shopID, id uuid.UUID) (catalog.Album, error) {
	row, err := s.q.GetDeletedAlbumForShop(ctx, db.GetDeletedAlbumForShopParams{ShopID: shopID, ID: id})
	return ProjectAlbum(row), repoError(err)
}

func (s *Catalog) RestoreAlbumTree(ctx context.Context, shopID uuid.UUID, album catalog.Album) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)
	var stamp pgtype.Timestamptz
	if album.DeletedAt != nil {
		stamp = timestamp(*album.DeletedAt)
	}
	if _, err := q.RestoreAlbumTreePhotos(ctx, db.RestoreAlbumTreePhotosParams{ID: album.ID, ShopID: shopID, DeletedAt: stamp}); err != nil {
		return fmt.Errorf("restore album photos: %w", err)
	}
	if _, err := q.RestoreAlbumTree(ctx, db.RestoreAlbumTreeParams{ID: album.ID, ShopID: shopID, DeletedAt: stamp}); err != nil {
		return fmt.Errorf("restore album: %w", err)
	}
	return tx.Commit(ctx)
}

func (s *Catalog) ListAlbumTreePhotos(ctx context.Context, albumID uuid.UUID) ([]catalog.PurgedPhoto, error) {
	rows, err := s.q.ListAlbumTreePhotos(ctx, albumID)
	return projectRows(rows, err, func(row db.ListAlbumTreePhotosRow) catalog.PurgedPhoto { return catalog.PurgedPhoto(row) })
}

func (s *Catalog) PurgeAlbum(ctx context.Context, shopID, id uuid.UUID) error {
	_, err := s.q.DeleteAlbum(ctx, db.DeleteAlbumParams{ShopID: shopID, ID: id})
	return err
}

func (s *Catalog) PurgeShopTrash(ctx context.Context, shopID uuid.UUID) ([]catalog.PurgedPhoto, error) {
	rows, err := s.q.PurgeShopTrash(ctx, shopID)
	return projectRows(rows, err, func(row db.PurgeShopTrashRow) catalog.PurgedPhoto { return catalog.PurgedPhoto(row) })
}

func (s *Catalog) PurgeDeletedAlbums(ctx context.Context, shopID uuid.UUID) error {
	_, err := s.q.PurgeDeletedAlbums(ctx, shopID)
	return err
}

func (s *Catalog) AddShopStorage(ctx context.Context, shopID uuid.UUID, delta int64) error {
	return s.q.AddShopStorageUsed(ctx, db.AddShopStorageUsedParams{ID: shopID, StorageUsed: delta})
}
