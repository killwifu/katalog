package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/db"
)

func optionalTime(t pgtype.Timestamptz) *time.Time {
	if t.Valid {
		return &t.Time
	}
	return nil
}

func ProjectAlbum(row db.Album) catalog.Album {
	return catalog.Album{
		ID: row.ID, ShopID: row.ShopID, ParentID: row.ParentID, Title: row.Title,
		CoverPhotoID: row.CoverPhotoID, SortOrder: row.SortOrder, HasPassword: row.PasswordHash != nil,
		PhotoCount: row.PhotoCount, CreatedAt: optionalTime(row.CreatedAt), UpdatedAt: optionalTime(row.UpdatedAt),
		CategoryID: row.CategoryID, Status: string(row.Status), Description: row.Description,
		BlockedByModerator: row.BlockedByModerator, DeletedAt: optionalTime(row.DeletedAt),
		Watermark: row.Watermark, Slug: row.Slug,
	}
}

func (s *Catalog) GetAlbum(ctx context.Context, shopID, id uuid.UUID) (catalog.Album, error) {
	row, err := s.q.GetAlbumForShop(ctx, db.GetAlbumForShopParams{ShopID: shopID, ID: id})
	return ProjectAlbum(row), repoError(err)
}

func (s *Catalog) CountAlbumChildren(ctx context.Context, id uuid.UUID) (int64, error) {
	return s.q.CountAlbumChildren(ctx, uuid.NullUUID{UUID: id, Valid: true})
}

func (s *Catalog) CreateAlbum(ctx context.Context, shopID uuid.UUID, update catalog.AlbumUpdate, watermark []byte, maxAlbums int64) (catalog.Album, error) {
	var row db.Album
	err := s.withOrderLock(ctx, shopID, func(q *db.Queries) error {
		count, err := q.CountAlbumsByShop(ctx, shopID)
		if err != nil {
			return fmt.Errorf("count albums: %w", err)
		}
		if count >= maxAlbums {
			return catalog.ErrAlbumLimit
		}
		row, err = q.CreateAlbum(ctx, db.CreateAlbumParams{
			ShopID: shopID, Title: update.Title, ParentID: update.ParentID, SortOrder: update.SortOrder,
		})
		if err != nil {
			return fmt.Errorf("create album: %w", err)
		}
		if string(row.Status) != update.Status {
			row, err = q.UpdateAlbum(ctx, db.UpdateAlbumParams{
				ID: row.ID, ShopID: shopID, ParentID: row.ParentID, Title: row.Title,
				SortOrder: row.SortOrder, Status: db.AlbumStatus(update.Status),
				CoverPhotoID: row.CoverPhotoID, Description: row.Description,
			})
			if err != nil {
				return fmt.Errorf("set album status: %w", err)
			}
		}
		if watermark != nil {
			row, err = q.SetAlbumWatermark(ctx, db.SetAlbumWatermarkParams{
				ID: row.ID, ShopID: shopID, Watermark: watermark,
			})
			if err != nil {
				return fmt.Errorf("set album watermark: %w", err)
			}
		}
		return nil
	})
	return ProjectAlbum(row), err
}

func (s *Catalog) ListAlbums(ctx context.Context, shopID uuid.UUID) ([]catalog.Album, error) {
	rows, err := s.q.ListAlbumsByShop(ctx, shopID)
	return projectRows(rows, err, ProjectAlbum)
}

func (s *Catalog) ListFirstReadyPhotos(ctx context.Context, shopID uuid.UUID) ([]catalog.AlbumCover, error) {
	rows, err := s.q.ListFirstReadyPhotos(ctx, shopID)
	return projectRows(rows, err, func(row db.ListFirstReadyPhotosRow) catalog.AlbumCover { return catalog.AlbumCover(row) })
}

func (s *Catalog) ListAlbumCategoryPairs(ctx context.Context, shopID uuid.UUID) ([]catalog.AlbumCategory, error) {
	rows, err := s.q.ListAlbumCategoryPairs(ctx, shopID)
	return projectRows(rows, err, func(row db.ListAlbumCategoryPairsRow) catalog.AlbumCategory { return catalog.AlbumCategory(row) })
}

func (s *Catalog) GetCoverPhoto(ctx context.Context, shopID, id uuid.UUID) (catalog.CoverPhoto, error) {
	row, err := s.q.GetPhotoForShop(ctx, db.GetPhotoForShopParams{ID: id, ShopID: shopID})
	return catalog.CoverPhoto{AlbumID: row.AlbumID, Status: string(row.Status), Deleted: row.DeletedAt.Valid}, repoError(err)
}

func (s *Catalog) UpdateAlbum(ctx context.Context, shopID, id uuid.UUID, update catalog.AlbumUpdate) (catalog.Album, error) {
	row, err := s.q.UpdateAlbum(ctx, db.UpdateAlbumParams{
		ID: id, ShopID: shopID, ParentID: update.ParentID, Title: update.Title,
		SortOrder: update.SortOrder, Status: db.AlbumStatus(update.Status),
		CoverPhotoID: update.CoverPhotoID, Description: update.Description,
	})
	return ProjectAlbum(row), err
}

func (s *Catalog) SetAlbumWatermark(ctx context.Context, shopID, id uuid.UUID, raw []byte) (catalog.Album, error) {
	row, err := s.q.SetAlbumWatermark(ctx, db.SetAlbumWatermarkParams{ID: id, ShopID: shopID, Watermark: raw})
	return ProjectAlbum(row), err
}

func (s *Catalog) SetAlbumPassword(ctx context.Context, shopID, id uuid.UUID, hash *string) (catalog.Album, error) {
	row, err := s.q.SetAlbumPassword(ctx, db.SetAlbumPasswordParams{ID: id, ShopID: shopID, PasswordHash: hash})
	return ProjectAlbum(row), err
}

func (s *Catalog) TrashAlbum(ctx context.Context, shopID, id uuid.UUID, when time.Time) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)
	stamp := timestamp(when)
	n, err := q.SoftDeleteAlbumTree(ctx, db.SoftDeleteAlbumTreeParams{ID: id, ShopID: shopID, DeletedAt: stamp})
	if err != nil || n == 0 {
		return false, err
	}
	if _, err := q.SoftDeleteAlbumTreePhotos(ctx, db.SoftDeleteAlbumTreePhotosParams{ID: id, ShopID: shopID, DeletedAt: stamp}); err != nil {
		return false, fmt.Errorf("delete album photos: %w", err)
	}
	return true, tx.Commit(ctx)
}
