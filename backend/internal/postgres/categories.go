package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/db"
)

func projectCategory(row db.Category) catalog.Category {
	return catalog.Category{
		ID: row.ID, ParentID: row.ParentID, Title: row.Title, Slug: row.Slug,
		SortOrder: row.SortOrder, IsHidden: row.IsHidden, OnHome: row.OnHome,
	}
}

func (s *Catalog) GetCategory(ctx context.Context, shopID, id uuid.UUID) (catalog.Category, error) {
	row, err := s.q.GetCategoryForShop(ctx, db.GetCategoryForShopParams{ID: id, ShopID: shopID})
	return projectCategory(row), repoError(err)
}

func (s *Catalog) ListCategories(ctx context.Context, shopID uuid.UUID) ([]catalog.Category, error) {
	rows, err := s.q.ListCategoriesByShop(ctx, shopID)
	return projectRows(rows, err, projectCategory)
}

func (s *Catalog) CreateCategory(ctx context.Context, shopID uuid.UUID, update catalog.CategoryUpdate) (catalog.Category, error) {
	var sortOrder int32
	if update.SortOrder != nil {
		sortOrder = *update.SortOrder
	}
	var row db.Category
	err := s.withOrderLock(ctx, shopID, func(q *db.Queries) error {
		var err error
		row, err = q.CreateCategory(ctx, db.CreateCategoryParams{
			ShopID: shopID, ParentID: update.ParentID,
			Title: update.Title, Slug: update.Slug, SortOrder: sortOrder,
		})
		return err
	})
	return projectCategory(row), catalogError(err)
}

func (s *Catalog) UpdateCategory(ctx context.Context, shopID, id uuid.UUID, update catalog.CategoryUpdate) (catalog.Category, error) {
	var sortOrder pgtype.Int4
	if update.SortOrder != nil {
		sortOrder = pgtype.Int4{Int32: *update.SortOrder, Valid: true}
	}
	row, err := s.q.UpdateCategory(ctx, db.UpdateCategoryParams{
		ID: id, ShopID: shopID, Title: update.Title, Slug: update.Slug,
		SortOrder: sortOrder, ParentID: update.ParentID,
	})
	return projectCategory(row), catalogError(err)
}

func (s *Catalog) CountCategoryChildren(ctx context.Context, id uuid.UUID) (int64, error) {
	return s.q.CountCategoryChildren(ctx, uuid.NullUUID{UUID: id, Valid: true})
}

func (s *Catalog) SetCategoryVisibility(ctx context.Context, shopID, id uuid.UUID, hidden, onHome bool) (catalog.Category, error) {
	row, err := s.q.SetCategoryVisibility(ctx, db.SetCategoryVisibilityParams{
		ID: id, ShopID: shopID, IsHidden: hidden, OnHome: onHome,
	})
	return projectCategory(row), err
}

func (s *Catalog) MoveCategoryAlbums(ctx context.Context, shopID, source, target uuid.UUID) error {
	return s.q.MoveAlbumsToCategory(ctx, db.MoveAlbumsToCategoryParams{ShopID: shopID, Source: source, Target: target})
}

func (s *Catalog) DeleteCategory(ctx context.Context, shopID, id uuid.UUID) (bool, error) {
	n, err := s.q.DeleteCategory(ctx, db.DeleteCategoryParams{ID: id, ShopID: shopID})
	return n > 0, err
}

func (s *Catalog) SyncShopPrimaryCategories(ctx context.Context, shopID uuid.UUID) error {
	return s.q.SyncShopPrimaryCategories(ctx, shopID)
}

func (s *Catalog) CheckAlbum(ctx context.Context, shopID, albumID uuid.UUID) error {
	_, err := s.q.GetAlbumForShop(ctx, db.GetAlbumForShopParams{ID: albumID, ShopID: shopID})
	return repoError(err)
}

func (s *Catalog) ChangeCategoryAlbum(ctx context.Context, shopID, categoryID, albumID uuid.UUID, add bool) (bool, error) {
	if !add {
		n, err := s.q.RemoveAlbumCategory(ctx, db.RemoveAlbumCategoryParams{ShopID: shopID, CategoryID: categoryID, AlbumID: albumID})
		return n > 0, err
	}

	// Serialize append positions so concurrent additions see the previous maximum.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("add album category: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)
	if err := q.LockCategoryForShop(ctx, db.LockCategoryForShopParams{ID: categoryID, ShopID: shopID}); err != nil {
		return false, fmt.Errorf("add album category: lock: %w", err)
	}
	n, err := q.AddAlbumCategory(ctx, db.AddAlbumCategoryParams{ShopID: shopID, CategoryID: categoryID, AlbumID: albumID})
	if err != nil {
		return false, fmt.Errorf("add album category: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("add album category: commit: %w", err)
	}
	return n > 0, nil
}

func (s *Catalog) SetAlbumCategory(ctx context.Context, shopID, albumID uuid.UUID, categoryID uuid.NullUUID) (catalog.Album, error) {
	row, err := s.q.SetAlbumCategory(ctx, db.SetAlbumCategoryParams{ShopID: shopID, ID: albumID, CategoryID: categoryID})
	return ProjectAlbum(row), repoError(err)
}

func (s *Catalog) ClearAlbumCategories(ctx context.Context, shopID, albumID uuid.UUID) error {
	return s.q.ClearAlbumCategories(ctx, db.ClearAlbumCategoriesParams{ShopID: shopID, AlbumID: albumID})
}

func (s *Catalog) SetCategoryAlbumOrder(ctx context.Context, shopID, id uuid.UUID, albums []uuid.UUID) error {
	_, err := s.q.SetCategoryAlbumOrder(ctx, db.SetCategoryAlbumOrderParams{ShopID: shopID, CategoryID: id, AlbumIds: albums})
	return err
}
