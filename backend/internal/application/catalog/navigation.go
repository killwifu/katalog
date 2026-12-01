package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

var ErrDuplicate = errors.New("already exists")

type Tab struct {
	ID        uuid.UUID
	Title     string
	Slug      string
	IsSystem  bool
	SortOrder int32
}

type Section struct {
	ID        uuid.UUID
	TabID     uuid.UUID
	Title     string
	SortOrder int32
	AlbumIDs  []uuid.UUID
}

type NavigationRepository interface {
	CreateTab(ctx context.Context, shopID uuid.UUID, title, slug string, sortOrder int32) (Tab, error)
	ListTabs(ctx context.Context, shopID uuid.UUID) ([]Tab, error)
	UpdateTab(ctx context.Context, shopID, tabID uuid.UUID, title string, sortOrder int32) (Tab, error)
	DeleteTab(ctx context.Context, shopID, tabID uuid.UUID) (bool, error)
	CheckTab(ctx context.Context, shopID, tabID uuid.UUID) error
	CreateSection(ctx context.Context, shopID, tabID uuid.UUID, title string, sortOrder int32) (Section, error)
	ListSections(ctx context.Context, shopID uuid.UUID) ([]Section, error)
	ListSectionAlbumIDs(ctx context.Context, sectionID uuid.UUID) ([]uuid.UUID, error)
	UpdateSection(ctx context.Context, shopID, sectionID uuid.UUID, title string, sortOrder int32) (Section, error)
	DeleteSection(ctx context.Context, shopID, sectionID uuid.UUID) (bool, error)
	CheckSection(ctx context.Context, shopID, sectionID uuid.UUID) error
	SetTabOrder(ctx context.Context, shopID uuid.UUID, ids []uuid.UUID) error
	ReplaceSectionAlbums(ctx context.Context, shopID, sectionID uuid.UUID, albumIDs []uuid.UUID) error
}

type Navigation struct {
	Repository NavigationRepository
	Notifier   Notifier
}

func validateNavigationTitle(raw string) (string, error) {
	title := strings.TrimSpace(raw)
	if title == "" || utf8.RuneCountInString(title) > 100 {
		return "", invalid("invalid_title", "title must be 1-100 characters")
	}
	return title, nil
}

func (s *Navigation) CreateTab(ctx context.Context, shop ShopRef, rawTitle, rawSlug string, order int32) (Tab, error) {
	title, err := validateNavigationTitle(rawTitle)
	if err != nil {
		return Tab{}, err
	}
	slug := strings.ToLower(strings.TrimSpace(rawSlug))
	if !ValidSlug(slug) {
		return Tab{}, invalid("invalid_slug", "slug must be 3-63 chars: a-z, 0-9, single dashes")
	}

	tab, err := s.Repository.CreateTab(ctx, shop.ID, title, slug, order)
	if errors.Is(err, ErrDuplicate) {
		return Tab{}, &application.Problem{
			Kind: application.Conflict, Code: "slug_taken", Message: "tab slug already used in this shop",
		}
	}
	if err != nil {
		return Tab{}, err
	}
	s.Notifier.Shop(shop.Slug)
	return tab, nil
}

func (s *Navigation) ListTabs(ctx context.Context, shopID uuid.UUID) ([]Tab, error) {
	return s.Repository.ListTabs(ctx, shopID)
}

func (s *Navigation) UpdateTab(ctx context.Context, shop ShopRef, id uuid.UUID, rawTitle string, order int32) (Tab, error) {
	title, err := validateNavigationTitle(rawTitle)
	if err != nil {
		return Tab{}, err
	}
	tab, err := s.Repository.UpdateTab(ctx, shop.ID, id, title, order)
	if errors.Is(err, application.ErrNotFound) {
		return Tab{}, notFound("tab not found")
	}
	if err != nil {
		return Tab{}, err
	}
	s.Notifier.Shop(shop.Slug)
	return tab, nil
}

func (s *Navigation) DeleteTab(ctx context.Context, shop ShopRef, id uuid.UUID) error {
	deleted, err := s.Repository.DeleteTab(ctx, shop.ID, id)
	if err != nil {
		return err
	}
	if !deleted {
		return notFound("tab not found or system")
	}
	s.Notifier.Shop(shop.Slug)
	return nil
}

// CheckedTab carries the shop-scoped tab lookup into section creation.
type CheckedTab struct {
	id   uuid.UUID
	shop ShopRef
}

func (s *Navigation) FindTab(ctx context.Context, shop ShopRef, id uuid.UUID) (CheckedTab, error) {
	err := s.Repository.CheckTab(ctx, shop.ID, id)
	if errors.Is(err, application.ErrNotFound) {
		return CheckedTab{}, notFound("tab not found")
	}
	return CheckedTab{id: id, shop: shop}, err
}

func (s *Navigation) CreateSection(ctx context.Context, tab CheckedTab, rawTitle string, order int32) (Section, error) {
	title, err := validateNavigationTitle(rawTitle)
	if err != nil {
		return Section{}, err
	}
	section, err := s.Repository.CreateSection(ctx, tab.shop.ID, tab.id, title, order)
	if err != nil {
		return Section{}, err
	}
	s.Notifier.Shop(tab.shop.Slug)
	return section, nil
}

func (s *Navigation) ListSections(ctx context.Context, shopID uuid.UUID) ([]Section, error) {
	sections, err := s.Repository.ListSections(ctx, shopID)
	if err != nil {
		return nil, err
	}
	for i := range sections {
		ids, err := s.Repository.ListSectionAlbumIDs(ctx, sections[i].ID)
		if err != nil {
			return nil, fmt.Errorf("list section albums: %w", err)
		}
		sections[i].AlbumIDs = ids
	}
	return sections, nil
}

func (s *Navigation) UpdateSection(ctx context.Context, shop ShopRef, id uuid.UUID, rawTitle string, order int32) (Section, error) {
	title, err := validateNavigationTitle(rawTitle)
	if err != nil {
		return Section{}, err
	}
	section, err := s.Repository.UpdateSection(ctx, shop.ID, id, title, order)
	if errors.Is(err, application.ErrNotFound) {
		return Section{}, notFound("section not found")
	}
	if err != nil {
		return Section{}, err
	}
	section.AlbumIDs, err = s.Repository.ListSectionAlbumIDs(ctx, section.ID)
	if err != nil {
		return Section{}, fmt.Errorf("list section albums: %w", err)
	}
	s.Notifier.Shop(shop.Slug)
	return section, nil
}

func (s *Navigation) DeleteSection(ctx context.Context, shop ShopRef, id uuid.UUID) error {
	deleted, err := s.Repository.DeleteSection(ctx, shop.ID, id)
	if err != nil {
		return err
	}
	if !deleted {
		return notFound("section not found")
	}
	s.Notifier.Shop(shop.Slug)
	return nil
}

type CheckedSection struct {
	id   uuid.UUID
	shop ShopRef
}

func (s *Navigation) FindSection(ctx context.Context, shop ShopRef, id uuid.UUID) (CheckedSection, error) {
	err := s.Repository.CheckSection(ctx, shop.ID, id)
	if errors.Is(err, application.ErrNotFound) {
		return CheckedSection{}, notFound("section not found")
	}
	return CheckedSection{id: id, shop: shop}, err
}

const maxSectionAlbums = 500

func (s *Navigation) SetTabOrder(ctx context.Context, shop ShopRef, rawIDs []string) error {
	if len(rawIDs) > maxSectionAlbums {
		return invalid("too_many_tabs", "too many tabs")
	}
	ids, err := parseIDs(rawIDs)
	if err != nil {
		return invalid("invalid_tab", "invalid tab id")
	}
	if err := s.Repository.SetTabOrder(ctx, shop.ID, ids); err != nil {
		return err
	}
	s.Notifier.Shop(shop.Slug)
	return nil
}

func (s *Navigation) SetSectionAlbums(ctx context.Context, section CheckedSection, rawIDs []string) error {
	if len(rawIDs) > maxSectionAlbums {
		return invalid("too_many_albums", fmt.Sprintf("section holds at most %d albums", maxSectionAlbums))
	}
	ids, err := parseIDs(rawIDs)
	if err != nil {
		return invalid("invalid_album", "invalid album id")
	}
	if err := s.Repository.ReplaceSectionAlbums(ctx, section.shop.ID, section.id, ids); err != nil {
		return err
	}
	s.Notifier.Shop(section.shop.Slug)
	return nil
}

func parseIDs(rawIDs []string) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(rawIDs))
	for _, raw := range rawIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}
