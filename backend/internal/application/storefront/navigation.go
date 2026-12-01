package storefront

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

func (s *Service) ListTab(ctx context.Context, shopSlug, tabSlug string) ([]SectionView, error) {
	shop, err := s.findShop(ctx, shopSlug)
	if err != nil {
		return nil, err
	}
	sections, err := s.sections(ctx, shop.ID, tabSlug)
	if err != nil {
		return nil, fmt.Errorf("list public sections: %w", err)
	}
	return sections, nil
}

// sections keeps empty sections so sellers can preview a newly created section.
func (s *Service) sections(ctx context.Context, shopID uuid.UUID, tabSlug string) ([]SectionView, error) {
	rows, err := s.Repository.SectionAlbums(ctx, shopID, tabSlug)
	if err != nil {
		return nil, err
	}
	out := make([]SectionView, 0)
	index := make(map[uuid.UUID]int, len(rows))
	for _, row := range rows {
		pos, seen := index[row.SectionID]
		if !seen {
			pos = len(out)
			index[row.SectionID] = pos
			out = append(out, SectionView{Title: row.Title, Albums: []AlbumView{}})
		}
		if row.Album != nil {
			out[pos].Albums = append(out[pos].Albums, albumSummary(*row.Album))
		}
	}
	return out, nil
}

func (s *Service) ListCategories(ctx context.Context, shopSlug string) ([]CategoryView, error) {
	shop, err := s.findShop(ctx, shopSlug)
	if err != nil {
		return nil, err
	}
	rows, err := s.Repository.Categories(ctx, shop.ID)
	if err != nil {
		return nil, fmt.Errorf("list public categories: %w", err)
	}
	slugByID := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		slugByID[row.ID] = row.Slug
	}
	out := make([]CategoryView, 0, len(rows))
	for _, row := range rows {
		item := CategoryView{Title: row.Title, Slug: row.Slug, AlbumCount: row.AlbumCount, OnHome: row.OnHome}
		if row.ParentID.Valid {
			if slug, ok := slugByID[row.ParentID.UUID]; ok {
				item.ParentSlug = &slug
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *Service) ListCategoryAlbums(ctx context.Context, shopSlug, categorySlug string) ([]AlbumView, error) {
	shop, err := s.findShop(ctx, shopSlug)
	if err != nil {
		return nil, err
	}
	albums, err := s.Repository.CategoryAlbums(ctx, shop.ID, categorySlug)
	if err != nil {
		return nil, fmt.Errorf("list category albums: %w", err)
	}
	out := make([]AlbumView, 0, len(albums))
	for _, album := range albums {
		out = append(out, albumSummary(album))
	}
	return out, nil
}
