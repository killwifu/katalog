package uploads

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/imagingmeta"
)

type LogoRepository interface {
	BeginLogoUpload(ctx context.Context, shopID, logoID uuid.UUID) error
	ClearLogo(ctx context.Context, shopID uuid.UUID) error
}

type LogoQueue interface {
	EnqueueLogo(ctx context.Context, shopID, logoID uuid.UUID) error
}

type LogoStore interface {
	ObjectStore
	RemovePhoto(context.Context, uuid.UUID, uuid.UUID, []int) error
}

type Logos struct {
	Repository LogoRepository
	Store      LogoStore
	Queue      LogoQueue
	Failures   interface {
		LogoFailure(ctx context.Context, logoID uuid.UUID) (reason string, found bool, err error)
	}
	Notifier interface{ Shop(string) }
	Log      *slog.Logger
}

type ShopLogo struct {
	ShopID   uuid.UUID
	ShopSlug string
	Active   uuid.NullUUID
	Pending  uuid.NullUUID
}

func (s *Logos) Presign(ctx context.Context, shopID uuid.UUID, size int64) (Presigned, error) {
	if size <= 0 || size > imagingmeta.MaxOriginalBytes {
		return Presigned{}, &application.Problem{
			Kind: application.Invalid, Code: "invalid_size",
			Message: fmt.Sprintf("size must be 1..%d bytes", imagingmeta.MaxOriginalBytes),
		}
	}
	logoID := uuid.New()
	url, err := s.Store.PresignOriginal(ctx, shopID, logoID, size, PresignTTL)
	if err != nil {
		return Presigned{}, fmt.Errorf("presign logo: %w", err)
	}
	if err := s.Repository.BeginLogoUpload(ctx, shopID, logoID); err != nil {
		return Presigned{}, fmt.Errorf("begin logo upload: %w", err)
	}
	return Presigned{PhotoID: logoID, URL: url}, nil
}

func logoMissing(message string) error {
	return &application.Problem{Kind: application.NotFound, Code: "not_found", Message: message}
}

func logoMatches(id uuid.UUID, logo uuid.NullUUID) bool {
	return logo.Valid && logo.UUID == id
}

func (s *Logos) Confirm(ctx context.Context, shop ShopLogo, rawID string) error {
	logoID, err := uuid.Parse(rawID)
	if err != nil {
		return logoMissing("logo not found")
	}
	if logoMatches(logoID, shop.Active) {
		return nil
	}
	if !logoMatches(logoID, shop.Pending) {
		return logoMissing("logo not found")
	}
	size, exists, err := s.Store.StatOriginal(ctx, shop.ShopID, logoID)
	if err != nil {
		return fmt.Errorf("stat logo: %w", err)
	}
	if !exists {
		return logoMissing("logo not uploaded")
	}
	if size > imagingmeta.MaxOriginalBytes {
		_ = s.Store.DeleteOriginal(ctx, shop.ShopID, logoID)
		return &application.Problem{Kind: application.Invalid, Code: "logo_too_large", Message: "logo must be at most 10 MB"}
	}
	if err := s.Queue.EnqueueLogo(ctx, shop.ShopID, logoID); err != nil {
		return fmt.Errorf("enqueue logo: %w", err)
	}
	return nil
}

type LogoStatus struct {
	State  string
	Reason string
}

func (s *Logos) Status(ctx context.Context, shop ShopLogo, rawID string) (LogoStatus, error) {
	logoID, err := uuid.Parse(rawID)
	if err != nil {
		return LogoStatus{}, logoMissing("logo not found")
	}
	if logoMatches(logoID, shop.Active) {
		return LogoStatus{State: "ready"}, nil
	}
	if !logoMatches(logoID, shop.Pending) {
		return LogoStatus{}, logoMissing("logo not found")
	}
	reason, found, err := s.Failures.LogoFailure(ctx, logoID)
	if err != nil {
		return LogoStatus{}, fmt.Errorf("logo status: %w", err)
	}
	if found {
		return LogoStatus{State: "failed", Reason: reason}, nil
	}
	return LogoStatus{State: "processing"}, nil
}

func (s *Logos) Delete(ctx context.Context, shop ShopLogo) error {
	if err := s.Repository.ClearLogo(ctx, shop.ShopID); err != nil {
		return fmt.Errorf("delete logo: %w", err)
	}
	if shop.Active.Valid {
		if err := s.Store.RemovePhoto(ctx, shop.ShopID, shop.Active.UUID, []int{imagingmeta.LogoSize}); err != nil {
			s.Log.Warn("remove logo objects", "shop_id", shop.ShopID, "error", err)
		}
	}
	s.Notifier.Shop(shop.ShopSlug)
	return nil
}
