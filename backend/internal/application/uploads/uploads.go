// Package uploads implements direct photo upload and confirmation.
package uploads

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/domain"
	"katalog/backend/internal/imagingmeta"
)

const PresignTTL = 15 * time.Minute

type Service struct {
	Repository Repository
	Store      ObjectStore
	Queue      Queue
	Limits     func(plan string) Limits
	Log        *slog.Logger
}

type Presigned struct {
	PhotoID uuid.UUID
	URL     string
}

func (s *Service) Presign(ctx context.Context, ownerID uuid.UUID, rawShopID, rawAlbumID string, size int64) (Presigned, error) {
	shop, err := s.ownedShop(ctx, ownerID, rawShopID)
	if err != nil {
		return Presigned{}, err
	}
	albumID, err := uuid.Parse(rawAlbumID)
	if err != nil {
		return Presigned{}, missingAlbum()
	}
	if err := s.Repository.CheckAlbum(ctx, shop.ID, albumID); err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return Presigned{}, missingAlbum()
		}
		return Presigned{}, fmt.Errorf("load album: %w", err)
	}
	if size <= 0 || size > imagingmeta.MaxOriginalBytes {
		return Presigned{}, &application.Problem{
			Kind: application.Invalid, Code: "invalid_size",
			Message: fmt.Sprintf("size must be 1..%d bytes", imagingmeta.MaxOriginalBytes),
		}
	}
	if shop.Suspended {
		return Presigned{}, &application.Problem{
			Kind: application.Forbidden, Code: "shop_suspended",
			Message: "shop is suspended by moderation: uploads are disabled",
		}
	}
	limits := s.Limits(shop.Plan)
	if shop.StorageUsed+size > limits.MaxStorage {
		return Presigned{}, &application.Problem{
			Kind: application.Forbidden, Code: "quota_exceeded",
			Message: "storage quota exceeded for current plan, upgrade your plan",
		}
	}

	id, err := s.Repository.CreateUpload(ctx, shop.ID, albumID, limits.MaxPhotos)
	if errors.Is(err, ErrPhotoQuota) {
		return Presigned{}, &application.Problem{
			Kind: application.Forbidden, Code: "photo_quota_exceeded",
			Message: fmt.Sprintf("plan photo limit reached (%d photos), upgrade your plan", limits.MaxPhotos),
		}
	}
	if err != nil {
		return Presigned{}, fmt.Errorf("create photo: %w", err)
	}
	url, err := s.Store.PresignOriginal(ctx, shop.ID, id, size, PresignTTL)
	if err != nil {
		return Presigned{}, fmt.Errorf("presign upload: %w", err)
	}
	return Presigned{PhotoID: id, URL: url}, nil
}

func missingAlbum() error {
	return &application.Problem{Kind: application.NotFound, Code: "not_found", Message: "album not found"}
}

func (s *Service) ownedShop(ctx context.Context, ownerID uuid.UUID, rawID string) (Shop, error) {
	notFound := &application.Problem{Kind: application.NotFound, Code: "not_found", Message: "shop not found"}
	id, err := uuid.Parse(rawID)
	if err != nil {
		return Shop{}, notFound
	}
	shop, err := s.Repository.FindOwnedShop(ctx, ownerID, id)
	if errors.Is(err, application.ErrNotFound) {
		return Shop{}, notFound
	}
	if err != nil {
		return Shop{}, fmt.Errorf("load shop: %w", err)
	}
	return shop, nil
}

type Confirmation struct {
	PhotoID string
	Status  string
	Error   string
	Code    string
}

func (s *Service) Confirm(ctx context.Context, ownerID uuid.UUID, rawShopID string, photoIDs []string) ([]Confirmation, error) {
	shop, err := s.ownedShop(ctx, ownerID, rawShopID)
	if err != nil {
		return nil, err
	}
	if len(photoIDs) == 0 || len(photoIDs) > 200 {
		return nil, &application.Problem{
			Kind: application.Invalid, Code: "invalid_photo_ids", Message: "photo_ids must contain 1..200 items",
		}
	}

	slots := make(map[uuid.UUID]*AlbumSlot)
	results := make([]Confirmation, 0, len(photoIDs))
	for _, raw := range photoIDs {
		results = append(results, s.confirmOne(ctx, shop, raw, slots))
	}
	return results, nil
}

// AlbumSlot preserves the batch's order directly after the cover. The
// repository resolves the first position and opens a slot under the album lock.
type AlbumSlot struct {
	Base   *int32
	Placed int32
}

func (s *Service) confirmOne(ctx context.Context, shop Shop, rawID string, slots map[uuid.UUID]*AlbumSlot) Confirmation {
	photoID, err := uuid.Parse(rawID)
	if err != nil {
		return Confirmation{PhotoID: rawID, Status: "error", Error: "invalid photo id"}
	}

	res := Confirmation{PhotoID: rawID}
	internal := func(message string, err error) Confirmation {
		s.Log.Error(message, "error", err)
		res.Status, res.Error = "error", "internal error"
		return res
	}
	photo, err := s.Repository.GetUpload(ctx, shop.ID, photoID)
	if errors.Is(err, application.ErrNotFound) || (err == nil && photo.Deleted) {
		res.Status, res.Error, res.Code = "error", "photo not found", "not_found"
		return res
	}
	if err != nil {
		return internal("confirm: load photo failed", err)
	}
	if photo.Status == domain.PhotoProcessing {
		if err := s.Queue.EnqueueConfirmedPhoto(ctx, photo.ID); err != nil {
			return internal("confirm: recover queue task failed", err)
		}
	}
	if photo.Status != domain.PhotoUploading {
		res.Status = photo.Status
		return res
	}

	size, exists, err := s.Store.StatOriginal(ctx, shop.ID, photo.ID)
	if err != nil {
		return internal("confirm: stat object failed", err)
	}
	if !exists {
		res.Status, res.Error, res.Code = "error", "object not uploaded", "object_not_uploaded"
		return res
	}
	// Older presigned links did not sign the object's size.
	if size > imagingmeta.MaxOriginalBytes {
		if err := s.Store.DeleteOriginal(ctx, shop.ID, photo.ID); err != nil {
			s.Log.Error("confirm: delete oversized original failed", "photo_id", photo.ID, "error", err)
		}
		if err := s.Repository.FailUpload(ctx, photo.ID, imagingmeta.FailFileTooLarge); err != nil {
			s.Log.Error("confirm: mark oversized photo failed", "photo_id", photo.ID, "error", err)
		}
		res.Status, res.Error = "failed", fmt.Sprintf("file is larger than %d bytes", imagingmeta.MaxOriginalBytes)
		res.Code = imagingmeta.FailFileTooLarge
		return res
	}

	slot := slots[photo.AlbumID]
	if slot == nil {
		slot = &AlbumSlot{}
		slots[photo.AlbumID] = slot
	}
	err = s.Repository.ConfirmUpload(ctx, shop.ID, photo, size, s.Limits(shop.Plan).MaxStorage, slot)
	switch {
	case errors.Is(err, ErrStorageQuota):
		res.Status, res.Error, res.Code = "error", "storage quota exceeded for current plan", "quota_exceeded"
		return res
	case errors.Is(err, ErrAlreadyQueued):
		if err := s.Queue.EnqueueConfirmedPhoto(ctx, photo.ID); err != nil {
			return internal("confirm: recover concurrent task failed", err)
		}
		res.Status = "processing"
		return res
	case err != nil:
		return internal("confirm: persist processing failed", err)
	}
	slot.Placed++

	if err := s.Queue.EnqueueConfirmedPhoto(ctx, photo.ID); err != nil {
		return internal("confirm: enqueue failed", err)
	}
	res.Status = "processing"
	return res
}
