package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/domain"
	"katalog/backend/internal/imagingmeta"
)

type Photo struct {
	ID         uuid.UUID
	ShopID     uuid.UUID
	AlbumID    uuid.UUID
	Caption    string
	Status     string
	Width      int32
	Height     int32
	SortOrder  int32
	FailReason string
	OrigSize   int64
	CreatedAt  *time.Time
	DeletedAt  *time.Time
}

type PhotoRepository interface {
	GetPhoto(ctx context.Context, id uuid.UUID) (Photo, error)
	FindPhotoOwnerShop(ctx context.Context, shopID, ownerID uuid.UUID) (ShopRef, error)
	CountAlbumPhotos(ctx context.Context, shopID, albumID uuid.UUID) (int64, error)
	ListAlbumPhotos(ctx context.Context, shopID, albumID uuid.UUID, limit, offset int32) ([]Photo, error)
	UpdatePhotoCaption(ctx context.Context, shopID, id uuid.UUID, caption string) (Photo, error)
	FlagPhoto(ctx context.Context, id uuid.UUID) error
	CancelUpload(ctx context.Context, shopID, id uuid.UUID) (bool, error)
	TrashPhoto(ctx context.Context, shopID, id uuid.UUID) (bool, error)
	RecountAlbumPhotos(ctx context.Context, albumID uuid.UUID) error
	SetPhotoOrder(ctx context.Context, shopID, albumID uuid.UUID, ids []uuid.UUID) error
}

type PhotoStore interface {
	RemovePhoto(context.Context, uuid.UUID, uuid.UUID, []int) error
	DownloadOriginal(context.Context, uuid.UUID, uuid.UUID) ([]byte, error)
}

type Photos struct {
	Repository PhotoRepository
	Store      PhotoStore
	Notifier   Notifier
	Log        *slog.Logger
	StopWords  []string
}

type OwnedPhoto struct {
	Photo Photo
	Shop  ShopRef
}

func (s *Photos) Owned(ctx context.Context, ownerID, photoID uuid.UUID) (OwnedPhoto, error) {
	photo, err := s.Repository.GetPhoto(ctx, photoID)
	if errors.Is(err, application.ErrNotFound) {
		return OwnedPhoto{}, notFound("photo not found")
	}
	if err != nil {
		return OwnedPhoto{}, fmt.Errorf("load photo: %w", err)
	}
	shop, err := s.Repository.FindPhotoOwnerShop(ctx, photo.ShopID, ownerID)
	if errors.Is(err, application.ErrNotFound) {
		return OwnedPhoto{}, notFound("photo not found")
	}
	if err != nil {
		return OwnedPhoto{}, fmt.Errorf("check photo ownership: %w", err)
	}
	return OwnedPhoto{Photo: photo, Shop: shop}, nil
}

const (
	PhotosPerPage    = 100
	MaxPhotosPerPage = 500
)

func (s *Photos) List(ctx context.Context, shopID, albumID uuid.UUID, page, perPage int) ([]Photo, int64, error) {
	total, err := s.Repository.CountAlbumPhotos(ctx, shopID, albumID)
	if err != nil {
		return nil, 0, fmt.Errorf("count photos: %w", err)
	}
	rows, err := s.Repository.ListAlbumPhotos(ctx, shopID, albumID, int32(perPage), int32((page-1)*perPage))
	return rows, total, err
}

func (s *Photos) Edit(ctx context.Context, owned OwnedPhoto, requestedCaption *string) (Photo, error) {
	photo := owned.Photo
	caption := photo.Caption
	if requestedCaption != nil {
		if utf8.RuneCountInString(*requestedCaption) > 2000 {
			return Photo{}, invalid("invalid_caption", "caption must be at most 2000 characters")
		}
		caption = *requestedCaption
	}
	out, err := s.Repository.UpdatePhotoCaption(ctx, photo.ShopID, photo.ID, caption)
	if err != nil {
		return Photo{}, err
	}
	if requestedCaption != nil && hasStopWord(s.StopWords, caption) {
		if err := s.Repository.FlagPhoto(ctx, photo.ID); err != nil {
			s.Log.Error("flag photo failed", "photo_id", photo.ID, "error", err)
		}
	}
	s.Notifier.Shop(owned.Shop.Slug)
	return out, nil
}

func hasStopWord(words []string, caption string) bool {
	if len(words) == 0 || caption == "" {
		return false
	}
	lower := strings.ToLower(caption)
	for _, word := range words {
		if strings.Contains(lower, strings.ToLower(word)) {
			return true
		}
	}
	return false
}

func (s *Photos) Delete(ctx context.Context, owned OwnedPhoto) error {
	photo := owned.Photo
	if photo.Status == domain.PhotoUploading {
		cancelled, err := s.Repository.CancelUpload(ctx, photo.ShopID, photo.ID)
		if err != nil {
			return fmt.Errorf("cancel upload: %w", err)
		}
		if cancelled {
			if err := s.Store.RemovePhoto(ctx, photo.ShopID, photo.ID, imagingmeta.DerivativeSizes()); err != nil {
				s.Log.Error("cancel upload: remove object failed", "photo_id", photo.ID, "error", err)
			}
			return nil
		}
		// A concurrent confirm already won. Treat it as a regular photo.
	}
	deleted, err := s.Repository.TrashPhoto(ctx, photo.ShopID, photo.ID)
	if err != nil {
		return err
	}
	if !deleted {
		return notFound("photo not found")
	}
	if err := s.Repository.RecountAlbumPhotos(ctx, photo.AlbumID); err != nil {
		s.Log.Error("delete: recount album photos failed", "error", err)
	}
	s.Notifier.Shop(owned.Shop.Slug)
	return nil
}

func (s *Photos) SetOrder(ctx context.Context, shop ShopRef, albumID uuid.UUID, rawIDs []string) error {
	if len(rawIDs) == 0 || len(rawIDs) > MaxPhotosPerPage {
		return invalid("invalid_order", fmt.Sprintf("photo_ids must hold 1..%d ids", MaxPhotosPerPage))
	}
	ids := make([]uuid.UUID, 0, len(rawIDs))
	seen := make(map[uuid.UUID]struct{}, len(rawIDs))
	for _, raw := range rawIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			return invalid("invalid_photo", "invalid photo id")
		}
		if _, exists := seen[id]; exists {
			return invalid("invalid_order", "photo_ids must be unique")
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if err := s.Repository.SetPhotoOrder(ctx, shop.ID, albumID, ids); err != nil {
		return err
	}
	s.Notifier.Shop(shop.Slug)
	return nil
}

type DownloadPlan struct {
	Photos   []Photo
	Selected bool
	Bytes    int64
}

func (s *Photos) PlanDownload(ctx context.Context, shopID, albumID uuid.UUID, selection string) (DownloadPlan, error) {
	var plan DownloadPlan
	var want map[string]struct{}
	if selection != "" {
		plan.Selected = true
		want = make(map[string]struct{})
		for _, raw := range strings.Split(selection, ",") {
			want[strings.TrimSpace(raw)] = struct{}{}
		}
	}
	const pageSize = 500
	for offset := int32(0); ; offset += pageSize {
		page, err := s.Repository.ListAlbumPhotos(ctx, shopID, albumID, pageSize, offset)
		if err != nil {
			return DownloadPlan{}, fmt.Errorf("list photos: %w", err)
		}
		for _, photo := range page {
			if photo.Status != domain.PhotoReady {
				continue
			}
			if _, selected := want[photo.ID.String()]; plan.Selected && !selected {
				continue
			}
			plan.Photos = append(plan.Photos, photo)
			plan.Bytes += photo.OrigSize
		}
		if len(page) < pageSize {
			break
		}
	}
	if len(plan.Photos) == 0 {
		return DownloadPlan{}, conflict("album_empty", "album has no photos to download")
	}
	return plan, nil
}

func (s *Photos) DownloadOriginal(ctx context.Context, photo Photo) ([]byte, error) {
	return s.Store.DownloadOriginal(ctx, photo.ShopID, photo.ID)
}
