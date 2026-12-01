package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

type Category struct {
	ID        uuid.UUID
	ParentID  uuid.NullUUID
	Title     string
	Slug      string
	SortOrder int32
	IsHidden  bool
	OnHome    bool
}

type CategoryInput struct {
	Title     string
	Slug      string
	ParentID  *string
	SortOrder *int32
}

type CategoryUpdate struct {
	Title     string
	Slug      string
	ParentID  uuid.NullUUID
	SortOrder *int32
}

type CategoryRepository interface {
	GetCategory(ctx context.Context, shopID, id uuid.UUID) (Category, error)
	ListCategories(ctx context.Context, shopID uuid.UUID) ([]Category, error)
	CreateCategory(ctx context.Context, shopID uuid.UUID, update CategoryUpdate) (Category, error)
	UpdateCategory(ctx context.Context, shopID, id uuid.UUID, update CategoryUpdate) (Category, error)
	CountCategoryChildren(ctx context.Context, id uuid.UUID) (int64, error)
	SetCategoryVisibility(ctx context.Context, shopID, id uuid.UUID, hidden, onHome bool) (Category, error)
	MoveCategoryAlbums(ctx context.Context, shopID, source, target uuid.UUID) error
	DeleteCategory(ctx context.Context, shopID, id uuid.UUID) (bool, error)
	SyncShopPrimaryCategories(context.Context, uuid.UUID) error
	ChangeCategoryAlbum(ctx context.Context, shopID, categoryID, albumID uuid.UUID, add bool) (bool, error)
	CheckAlbum(ctx context.Context, shopID, albumID uuid.UUID) error
	SetAlbumCategory(ctx context.Context, shopID, albumID uuid.UUID, categoryID uuid.NullUUID) (Album, error)
	ClearAlbumCategories(ctx context.Context, shopID, albumID uuid.UUID) error
	SetCategoryAlbumOrder(ctx context.Context, shopID, id uuid.UUID, albums []uuid.UUID) error
}

type Categories struct {
	Repository CategoryRepository
	Notifier   Notifier
	Log        *slog.Logger
}

func (s *Categories) Get(ctx context.Context, shopID, id uuid.UUID) (Category, error) {
	current, err := s.Repository.GetCategory(ctx, shopID, id)
	if errors.Is(err, application.ErrNotFound) {
		return Category{}, notFound("category not found")
	}
	return current, err
}

func (s *Categories) SetVisibility(ctx context.Context, shop ShopRef, current Category, hidden, onHome *bool) (Category, error) {
	nextHidden, nextOnHome := current.IsHidden, current.OnHome
	if hidden != nil {
		nextHidden = *hidden
	}
	if onHome != nil {
		nextOnHome = *onHome
	}
	updated, err := s.Repository.SetCategoryVisibility(ctx, shop.ID, current.ID, nextHidden, nextOnHome)
	if err != nil {
		return Category{}, err
	}
	s.Notifier.Shop(shop.Slug)
	return updated, nil
}

func (s *Categories) validate(ctx context.Context, shopID, currentID uuid.UUID, input CategoryInput) (CategoryUpdate, error) {
	title := strings.TrimSpace(input.Title)
	if title == "" || utf8.RuneCountInString(title) > 200 {
		return CategoryUpdate{}, invalid("invalid_title", "title must be 1-200 characters")
	}
	slug := strings.ToLower(strings.TrimSpace(input.Slug))
	if !ValidSlug(slug) {
		return CategoryUpdate{}, invalid("invalid_slug", "slug must be 3-63 chars: a-z, 0-9, single dashes")
	}

	out := CategoryUpdate{Title: title, Slug: slug, SortOrder: input.SortOrder}
	if input.ParentID == nil || *input.ParentID == "" {
		return out, nil
	}
	parentID, err := uuid.Parse(*input.ParentID)
	if err != nil {
		return CategoryUpdate{}, invalid("invalid_parent", "invalid parent_id")
	}
	if currentID != uuid.Nil && parentID == currentID {
		return CategoryUpdate{}, invalid("invalid_parent", "category cannot be its own parent")
	}
	parent, err := s.Repository.GetCategory(ctx, shopID, parentID)
	if errors.Is(err, application.ErrNotFound) {
		return CategoryUpdate{}, notFound("parent category not found")
	}
	if err != nil {
		return CategoryUpdate{}, fmt.Errorf("load parent category: %w", err)
	}
	if parent.ParentID.Valid {
		return CategoryUpdate{}, invalid("too_deep", "categories can be nested at most 2 levels")
	}
	if currentID != uuid.Nil {
		count, err := s.Repository.CountCategoryChildren(ctx, currentID)
		if err != nil {
			return CategoryUpdate{}, fmt.Errorf("count category children: %w", err)
		}
		if count > 0 {
			return CategoryUpdate{}, invalid("too_deep", "category has subcategories and cannot itself be nested")
		}
	}
	out.ParentID = uuid.NullUUID{UUID: parentID, Valid: true}
	return out, nil
}

func categoryWriteError(err error) error {
	if errors.Is(err, ErrDuplicate) {
		return &application.Problem{
			Kind: application.Conflict, Code: "slug_taken", Message: "category slug already used in this shop",
		}
	}
	return err
}

func (s *Categories) Create(ctx context.Context, shop ShopRef, input CategoryInput) (Category, error) {
	update, err := s.validate(ctx, shop.ID, uuid.Nil, input)
	if err != nil {
		return Category{}, err
	}
	category, err := s.Repository.CreateCategory(ctx, shop.ID, update)
	if err != nil {
		return Category{}, categoryWriteError(err)
	}
	s.Notifier.Shop(shop.Slug)
	return category, nil
}

func (s *Categories) List(ctx context.Context, shopID uuid.UUID) ([]Category, error) {
	return s.Repository.ListCategories(ctx, shopID)
}

func (s *Categories) Update(ctx context.Context, shop ShopRef, id uuid.UUID, input CategoryInput) (Category, error) {
	update, err := s.validate(ctx, shop.ID, id, input)
	if err != nil {
		return Category{}, err
	}
	category, err := s.Repository.UpdateCategory(ctx, shop.ID, id, update)
	if errors.Is(err, application.ErrNotFound) {
		return Category{}, notFound("category not found")
	}
	if err != nil {
		return Category{}, categoryWriteError(err)
	}
	s.Notifier.Shop(shop.Slug)
	return category, nil
}

func (s *Categories) Delete(ctx context.Context, shop ShopRef, id uuid.UUID, moveTo string) error {
	if moveTo != "" {
		targetID, err := uuid.Parse(moveTo)
		if err != nil {
			return invalid("invalid_move_to", "invalid move_to")
		}
		if targetID == id {
			return invalid("invalid_move_to", "cannot move albums into the category being deleted")
		}
		target, err := s.Repository.GetCategory(ctx, shop.ID, targetID)
		if errors.Is(err, application.ErrNotFound) {
			return notFound("target category not found")
		}
		if err != nil {
			return fmt.Errorf("load target category: %w", err)
		}
		if target.ParentID.Valid && target.ParentID.UUID == id {
			return invalid("invalid_move_to", "cannot move albums into a subcategory of the category being deleted")
		}
		// Moving precedes deletion, which cascades to the album links.
		if err := s.Repository.MoveCategoryAlbums(ctx, shop.ID, id, targetID); err != nil {
			return fmt.Errorf("move albums: %w", err)
		}
	}

	deleted, err := s.Repository.DeleteCategory(ctx, shop.ID, id)
	if err != nil {
		return err
	}
	if !deleted {
		return notFound("category not found")
	}
	s.syncPrimary(ctx, shop.ID)
	s.Notifier.Shop(shop.Slug)
	return nil
}

func (s *Categories) syncPrimary(ctx context.Context, shopID uuid.UUID) {
	if err := s.Repository.SyncShopPrimaryCategories(ctx, shopID); err != nil {
		s.Log.Error("sync primary categories failed", "shop_id", shopID, "error", err)
	}
}

func (s *Categories) ChangeAlbum(ctx context.Context, shop ShopRef, categoryID, albumID uuid.UUID, add bool) error {
	changed, err := s.Repository.ChangeCategoryAlbum(ctx, shop.ID, categoryID, albumID, add)
	if err != nil {
		return err
	}
	if !changed {
		if !add {
			return notFound("album is not in this category")
		}
		// An existing link is an idempotent success. A foreign ID is a 404.
		if _, err := s.Repository.GetCategory(ctx, shop.ID, categoryID); err != nil {
			return notFound("category not found")
		}
		if err := s.Repository.CheckAlbum(ctx, shop.ID, albumID); err != nil {
			return notFound("album not found")
		}
	}
	s.syncPrimary(ctx, shop.ID)
	s.Notifier.Shop(shop.Slug)
	return nil
}

func (s *Categories) SetAlbumCategory(ctx context.Context, shop ShopRef, albumID uuid.UUID, rawCategoryID *string) (Album, error) {
	var categoryID uuid.NullUUID
	if rawCategoryID != nil && *rawCategoryID != "" {
		id, err := uuid.Parse(*rawCategoryID)
		if err != nil {
			return Album{}, invalid("invalid_category", "invalid category_id")
		}
		if _, err := s.Get(ctx, shop.ID, id); err != nil {
			return Album{}, fmt.Errorf("load category: %w", err)
		}
		categoryID = uuid.NullUUID{UUID: id, Valid: true}
	}

	album, err := s.Repository.SetAlbumCategory(ctx, shop.ID, albumID, categoryID)
	if errors.Is(err, application.ErrNotFound) {
		return Album{}, notFound("album not found")
	}
	if err != nil {
		return Album{}, err
	}
	if err := s.Repository.ClearAlbumCategories(ctx, shop.ID, albumID); err != nil {
		return Album{}, fmt.Errorf("clear album categories: %w", err)
	}
	if categoryID.Valid {
		if _, err := s.Repository.ChangeCategoryAlbum(ctx, shop.ID, categoryID.UUID, albumID, true); err != nil {
			return Album{}, fmt.Errorf("add album category: %w", err)
		}
	}
	s.Notifier.Shop(shop.Slug)
	return album, nil
}

const maxCategoryAlbumOrder = 1000

func (s *Categories) SetAlbumOrder(ctx context.Context, shop ShopRef, id uuid.UUID, rawIDs []string) error {
	if len(rawIDs) == 0 || len(rawIDs) > maxCategoryAlbumOrder {
		return invalid("invalid_order", fmt.Sprintf("album_ids must hold 1..%d ids", maxCategoryAlbumOrder))
	}
	ids := make([]uuid.UUID, 0, len(rawIDs))
	seen := make(map[uuid.UUID]struct{}, len(rawIDs))
	for _, raw := range rawIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			return invalid("invalid_album", "invalid album id")
		}
		if _, exists := seen[id]; exists {
			return invalid("invalid_order", "album_ids must be unique")
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if _, err := s.Get(ctx, shop.ID, id); err != nil {
		return fmt.Errorf("load category: %w", err)
	}
	if err := s.Repository.SetCategoryAlbumOrder(ctx, shop.ID, id, ids); err != nil {
		return err
	}
	s.Notifier.Shop(shop.Slug)
	return nil
}
