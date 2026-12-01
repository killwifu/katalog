package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"katalog/backend/internal/application"
	"katalog/backend/internal/domain"
	"time"

	"github.com/google/uuid"
)

type Album struct {
	ID                 uuid.UUID
	ShopID             uuid.UUID
	ParentID           uuid.NullUUID
	Title              string
	CoverPhotoID       uuid.NullUUID
	SortOrder          int32
	HasPassword        bool
	PhotoCount         int32
	CreatedAt          *time.Time
	UpdatedAt          *time.Time
	CategoryID         uuid.NullUUID
	Status             string
	Description        string
	BlockedByModerator bool
	DeletedAt          *time.Time
	Watermark          []byte
	Slug               string
}

const (
	maxAlbumsPerShop    = 1000
	maxAlbumDescription = 3500
)

var ErrAlbumLimit = errors.New("album limit reached")

type AlbumRepository interface {
	GetAlbum(ctx context.Context, shopID, id uuid.UUID) (Album, error)
	CountAlbumChildren(ctx context.Context, id uuid.UUID) (int64, error)
	CreateAlbum(ctx context.Context, shopID uuid.UUID, update AlbumUpdate, watermark []byte, maxAlbums int64) (Album, error)
	ListAlbums(ctx context.Context, shopID uuid.UUID) ([]Album, error)
	ListFirstReadyPhotos(ctx context.Context, shopID uuid.UUID) ([]AlbumCover, error)
	ListAlbumCategoryPairs(ctx context.Context, shopID uuid.UUID) ([]AlbumCategory, error)
	GetCoverPhoto(ctx context.Context, shopID, id uuid.UUID) (CoverPhoto, error)
	UpdateAlbum(ctx context.Context, shopID, id uuid.UUID, update AlbumUpdate) (Album, error)
	SetAlbumWatermark(ctx context.Context, shopID, id uuid.UUID, raw []byte) (Album, error)
	SetAlbumPassword(ctx context.Context, shopID, id uuid.UUID, hash *string) (Album, error)
	TrashAlbum(ctx context.Context, shopID, id uuid.UUID, when time.Time) (bool, error)
}

type Albums struct {
	Repository    AlbumRepository
	Notifier      Notifier
	HashPassword  func(string) (string, error)
	EnqueueRender func(context.Context, uuid.UUID) error
}

type CreateAlbum struct {
	Title     string
	ParentID  *string
	SortOrder int32
	Status    *string
	Watermark json.RawMessage
}

type EditAlbum struct {
	Title        *string
	SortOrder    *int32
	Status       *string
	Description  *string
	CoverPhotoID *string
	ParentID     *string
	Password     *string
	Watermark    json.RawMessage
}

type AlbumUpdate struct {
	Title        string
	SortOrder    int32
	Status       string
	Description  string
	ParentID     uuid.NullUUID
	CoverPhotoID uuid.NullUUID
}

type AlbumCover struct {
	AlbumID uuid.UUID
	ID      uuid.UUID
}

type AlbumCategory struct {
	AlbumID    uuid.UUID
	CategoryID uuid.UUID
	SortOrder  int32
}

type CoverPhoto struct {
	AlbumID uuid.UUID
	Status  string
	Deleted bool
}

type AlbumListItem struct {
	Album
	FallbackCover uuid.UUID
	CategoryIDs   []uuid.UUID
	CategoryPos   map[uuid.UUID]int32
}

func (s *Albums) Get(ctx context.Context, shopID, id uuid.UUID) (Album, error) {
	album, err := s.Repository.GetAlbum(ctx, shopID, id)
	if errors.Is(err, application.ErrNotFound) {
		return Album{}, notFound("album not found")
	}
	return album, err
}

func validAlbumTitle(title string) bool { return title != "" && utf8.RuneCountInString(title) <= 200 }

func albumStatus(current string, input *string) (string, error) {
	if input == nil {
		return current, nil
	}
	switch *input {
	case "published", "unlisted", "draft":
		return *input, nil
	default:
		return "", invalid("invalid_status", "status must be published, unlisted or draft")
	}
}

func (s *Albums) Create(ctx context.Context, shop ShopRef, plan string, req CreateAlbum) (Album, error) {
	title := strings.TrimSpace(req.Title)
	if !validAlbumTitle(title) {
		return Album{}, invalid("invalid_title", "title must be 1-200 characters")
	}
	status, err := albumStatus("published", req.Status)
	if err != nil {
		return Album{}, err
	}
	parent, err := s.resolveParent(ctx, shop.ID, uuid.Nil, req.ParentID)
	if err != nil {
		return Album{}, err
	}
	var wm []byte
	if len(req.Watermark) > 0 {
		wm, err = parseAlbumWatermark(req.Watermark)
		if err != nil {
			return Album{}, err
		}
		if err := WatermarkChange(plan, nil, wm, false); err != nil {
			return Album{}, err
		}
	}

	album, err := s.Repository.CreateAlbum(ctx, shop.ID, AlbumUpdate{
		Title: title, ParentID: parent, SortOrder: req.SortOrder, Status: status,
	}, wm, maxAlbumsPerShop)
	if errors.Is(err, ErrAlbumLimit) {
		return Album{}, conflict("album_limit", fmt.Sprintf("shop holds at most %d albums", maxAlbumsPerShop))
	}
	if err != nil {
		return Album{}, err
	}
	s.Notifier.Shop(shop.Slug)
	return album, nil
}

func (s *Albums) List(ctx context.Context, shopID uuid.UUID) ([]AlbumListItem, error) {
	albums, err := s.Repository.ListAlbums(ctx, shopID)
	if err != nil {
		return nil, err
	}
	covers, err := s.Repository.ListFirstReadyPhotos(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("list first photos: %w", err)
	}
	fallback := make(map[uuid.UUID]uuid.UUID, len(covers))
	for _, cover := range covers {
		fallback[cover.AlbumID] = cover.ID
	}
	pairs, err := s.Repository.ListAlbumCategoryPairs(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("list album categories: %w", err)
	}
	categories := make(map[uuid.UUID][]uuid.UUID, len(pairs))
	positions := make(map[uuid.UUID]map[uuid.UUID]int32, len(pairs))
	for _, pair := range pairs {
		categories[pair.AlbumID] = append(categories[pair.AlbumID], pair.CategoryID)
		if positions[pair.AlbumID] == nil {
			positions[pair.AlbumID] = make(map[uuid.UUID]int32)
		}
		positions[pair.AlbumID][pair.CategoryID] = pair.SortOrder
	}
	out := make([]AlbumListItem, 0, len(albums))
	for _, album := range albums {
		out = append(out, AlbumListItem{
			Album: album, FallbackCover: fallback[album.ID],
			CategoryIDs: categories[album.ID], CategoryPos: positions[album.ID],
		})
	}
	return out, nil
}

func (s *Albums) resolveParent(ctx context.Context, shopID, self uuid.UUID, raw *string) (uuid.NullUUID, error) {
	if raw == nil || *raw == "" {
		return uuid.NullUUID{}, nil
	}
	id, err := uuid.Parse(*raw)
	if err != nil {
		return uuid.NullUUID{}, invalid("invalid_parent", "invalid parent_id")
	}
	if self != uuid.Nil && id == self {
		return uuid.NullUUID{}, invalid("invalid_parent", "album cannot be its own parent")
	}
	parent, err := s.Repository.GetAlbum(ctx, shopID, id)
	if errors.Is(err, application.ErrNotFound) {
		return uuid.NullUUID{}, notFound("parent album not found")
	}
	if err != nil {
		return uuid.NullUUID{}, fmt.Errorf("load parent album: %w", err)
	}
	if parent.ParentID.Valid {
		return uuid.NullUUID{}, invalid("too_deep", "albums can be nested at most 2 levels")
	}
	if self != uuid.Nil {
		count, err := s.Repository.CountAlbumChildren(ctx, self)
		if err != nil {
			return uuid.NullUUID{}, fmt.Errorf("count album children: %w", err)
		}
		if count > 0 {
			return uuid.NullUUID{}, invalid("too_deep", "album has sub-albums and cannot itself be nested")
		}
	}
	return uuid.NullUUID{UUID: id, Valid: true}, nil
}

func (s *Albums) resolveCover(ctx context.Context, album Album, raw string) (uuid.NullUUID, error) {
	if raw == "" {
		return uuid.NullUUID{}, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.NullUUID{}, invalid("invalid_cover", "invalid cover_photo_id")
	}
	photo, err := s.Repository.GetCoverPhoto(ctx, album.ShopID, id)
	if errors.Is(err, application.ErrNotFound) {
		return uuid.NullUUID{}, notFound("cover photo not found")
	}
	if err != nil {
		return uuid.NullUUID{}, fmt.Errorf("load cover photo: %w", err)
	}
	if photo.AlbumID != album.ID {
		return uuid.NullUUID{}, invalid("invalid_cover", "cover photo must belong to this album")
	}
	if photo.Deleted || (photo.Status != domain.PhotoReady && photo.Status != domain.PhotoProcessing) {
		return uuid.NullUUID{}, invalid("invalid_cover", "cover photo must be an uploaded photo")
	}
	return uuid.NullUUID{UUID: id, Valid: true}, nil
}

func (s *Albums) Edit(ctx context.Context, shop ShopRef, plan string, album Album, req EditAlbum) (Album, error) {
	next := AlbumUpdate{
		Title: album.Title, SortOrder: album.SortOrder, Status: album.Status,
		ParentID: album.ParentID, CoverPhotoID: album.CoverPhotoID, Description: album.Description,
	}
	if req.Title != nil {
		next.Title = strings.TrimSpace(*req.Title)
		if !validAlbumTitle(next.Title) {
			return Album{}, invalid("invalid_title", "title must be 1-200 characters")
		}
	}
	if req.SortOrder != nil {
		next.SortOrder = *req.SortOrder
	}
	status, err := albumStatus(next.Status, req.Status)
	if err != nil {
		return Album{}, err
	}
	next.Status = status
	if req.Description != nil {
		if utf8.RuneCountInString(*req.Description) > maxAlbumDescription {
			return Album{}, invalid("invalid_description", fmt.Sprintf("description must be at most %d characters", maxAlbumDescription))
		}
		next.Description = *req.Description
	}
	if req.CoverPhotoID != nil {
		next.CoverPhotoID, err = s.resolveCover(ctx, album, *req.CoverPhotoID)
		if err != nil {
			return Album{}, err
		}
	}
	if req.ParentID != nil {
		next.ParentID, err = s.resolveParent(ctx, shop.ID, album.ID, req.ParentID)
		if err != nil {
			return Album{}, err
		}
	}

	newHash, err := s.passwordChange(album, plan, req.Password)
	if err != nil {
		return Album{}, err
	}
	var wm []byte
	if len(req.Watermark) > 0 {
		wm, err = parseAlbumWatermark(req.Watermark)
		if err != nil {
			return Album{}, err
		}
		if err := WatermarkChange(plan, album.Watermark, wm, false); err != nil {
			return Album{}, err
		}
	}

	out, err := s.Repository.UpdateAlbum(ctx, shop.ID, album.ID, next)
	if err != nil {
		return Album{}, err
	}
	if len(req.Watermark) > 0 {
		out, err = s.Repository.SetAlbumWatermark(ctx, shop.ID, album.ID, wm)
		if err != nil {
			return Album{}, fmt.Errorf("set album watermark: %w", err)
		}
		// Resending the same setting must recover a failed queue dispatch.
		if err := s.EnqueueRender(ctx, album.ID); err != nil {
			return Album{}, fmt.Errorf("enqueue rewatermark: %w", err)
		}
	}
	if req.Password != nil {
		out, err = s.Repository.SetAlbumPassword(ctx, shop.ID, album.ID, newHash)
		if err != nil {
			return Album{}, fmt.Errorf("set album password: %w", err)
		}
	}
	s.Notifier.Shop(shop.Slug)
	return out, nil
}

func (s *Albums) passwordChange(album Album, plan string, password *string) (*string, error) {
	if password == nil {
		return nil, nil
	}
	if plan == domain.PlanFree && (*password != "" || album.HasPassword) {
		return nil, forbidden("password_plan_required", "album passwords are not available on the free plan")
	}
	if *password == "" {
		return nil, nil
	}
	length := utf8.RuneCountInString(*password)
	if length < domain.MinAlbumPassword || length > domain.MaxAlbumPassword {
		return nil, invalid("invalid_password", fmt.Sprintf("password must be %d-%d characters", domain.MinAlbumPassword, domain.MaxAlbumPassword))
	}
	hash, err := s.HashPassword(*password)
	if err != nil {
		return nil, fmt.Errorf("hash album password: %w", err)
	}
	return &hash, nil
}

func (s *Albums) Delete(ctx context.Context, shop ShopRef, albumID uuid.UUID) error {
	// All rows in the tree use the same timestamp so restore can tell which
	// photos were already deleted before the album moved to trash.
	removed, err := s.Repository.TrashAlbum(ctx, shop.ID, albumID, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil {
		return err
	}
	if !removed {
		return notFound("album not found")
	}
	s.Notifier.Shop(shop.Slug)
	return nil
}
