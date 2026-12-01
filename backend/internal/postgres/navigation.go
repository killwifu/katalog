package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/db"
)

func projectTab(row db.Tab) catalog.Tab {
	return catalog.Tab{ID: row.ID, Title: row.Title, Slug: row.Slug, IsSystem: row.IsSystem, SortOrder: row.SortOrder}
}

func projectSection(row db.Section) catalog.Section {
	return catalog.Section{ID: row.ID, TabID: row.TabID, Title: row.Title, SortOrder: row.SortOrder}
}

func (s *Catalog) CreateTab(ctx context.Context, shopID uuid.UUID, title, slug string, order int32) (catalog.Tab, error) {
	var row db.Tab
	err := s.withOrderLock(ctx, shopID, func(q *db.Queries) error {
		var err error
		row, err = q.CreateTab(ctx, db.CreateTabParams{ShopID: shopID, Title: title, Slug: slug, SortOrder: order})
		return err
	})
	return projectTab(row), catalogError(err)
}

func (s *Catalog) ListTabs(ctx context.Context, shopID uuid.UUID) ([]catalog.Tab, error) {
	rows, err := s.q.ListTabsByShop(ctx, shopID)
	return projectRows(rows, err, projectTab)
}

func (s *Catalog) UpdateTab(ctx context.Context, shopID, id uuid.UUID, title string, order int32) (catalog.Tab, error) {
	row, err := s.q.UpdateTab(ctx, db.UpdateTabParams{ID: id, ShopID: shopID, Title: title, SortOrder: order})
	return projectTab(row), repoError(err)
}

func (s *Catalog) DeleteTab(ctx context.Context, shopID, id uuid.UUID) (bool, error) {
	n, err := s.q.DeleteCustomTab(ctx, db.DeleteCustomTabParams{ID: id, ShopID: shopID})
	return n > 0, err
}

func (s *Catalog) CheckTab(ctx context.Context, shopID, id uuid.UUID) error {
	_, err := s.q.GetTabForShop(ctx, db.GetTabForShopParams{ID: id, ShopID: shopID})
	return repoError(err)
}

func (s *Catalog) CreateSection(ctx context.Context, shopID, tabID uuid.UUID, title string, order int32) (catalog.Section, error) {
	var row db.Section
	err := s.withOrderLock(ctx, shopID, func(q *db.Queries) error {
		var err error
		row, err = q.CreateSection(ctx, db.CreateSectionParams{TabID: tabID, Title: title, SortOrder: order})
		return err
	})
	return projectSection(row), repoError(err)
}

func (s *Catalog) ListSections(ctx context.Context, shopID uuid.UUID) ([]catalog.Section, error) {
	rows, err := s.q.ListSectionsByShop(ctx, shopID)
	return projectRows(rows, err, func(row db.ListSectionsByShopRow) catalog.Section {
		return catalog.Section{ID: row.ID, TabID: row.TabID, Title: row.Title, SortOrder: row.SortOrder}
	})
}

func (s *Catalog) ListSectionAlbumIDs(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	return s.q.ListSectionAlbumIDs(ctx, id)
}

func (s *Catalog) UpdateSection(ctx context.Context, shopID, id uuid.UUID, title string, order int32) (catalog.Section, error) {
	row, err := s.q.UpdateSection(ctx, db.UpdateSectionParams{ID: id, ShopID: shopID, Title: title, SortOrder: order})
	return projectSection(row), repoError(err)
}

func (s *Catalog) DeleteSection(ctx context.Context, shopID, id uuid.UUID) (bool, error) {
	n, err := s.q.DeleteSection(ctx, db.DeleteSectionParams{ID: id, ShopID: shopID})
	return n > 0, err
}

func (s *Catalog) CheckSection(ctx context.Context, shopID, id uuid.UUID) error {
	_, err := s.q.GetSectionForShop(ctx, db.GetSectionForShopParams{ID: id, ShopID: shopID})
	return repoError(err)
}

func (s *Catalog) SetTabOrder(ctx context.Context, shopID uuid.UUID, ids []uuid.UUID) error {
	_, err := s.q.SetTabOrder(ctx, db.SetTabOrderParams{ShopID: shopID, Column2: ids})
	return err
}

func (s *Catalog) ReplaceSectionAlbums(ctx context.Context, shopID, id uuid.UUID, albumIDs []uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)
	if err := q.ClearSectionAlbums(ctx, id); err != nil {
		return fmt.Errorf("clear section: %w", err)
	}
	for i, albumID := range albumIDs {
		if err := q.AddAlbumToSection(ctx, db.AddAlbumToSectionParams{
			ID: albumID, SectionID: id, SortOrder: int32(i), ShopID: shopID,
		}); err != nil {
			return fmt.Errorf("add album to section: %w", err)
		}
	}
	return tx.Commit(ctx)
}
