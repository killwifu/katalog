package jobs

import (
	"context"
	"katalog/backend/internal/application"

	"github.com/google/uuid"
)

var ErrNotFound = application.ErrNotFound

type PhotoRef struct {
	ID     uuid.UUID
	ShopID uuid.UUID
}

type Photo struct {
	ID       uuid.UUID
	ShopID   uuid.UUID
	AlbumID  uuid.UUID
	Status   string
	OrigSize int64
	DrvSize  int64
}

type Shop struct {
	ID           uuid.UUID
	OwnerID      uuid.UUID
	Name         string
	Slug         string
	Settings     []byte
	LogoID       uuid.NullUUID
	LogoUploadID uuid.NullUUID
}

type ExpiredPhoto struct {
	ID     uuid.UUID
	ShopID uuid.UUID
	Bytes  int64
}

type Dimensions struct {
	Width  int32
	Height int32
	PHash  int64
}

type MediaRepository interface {
	GetPhoto(context.Context, uuid.UUID) (Photo, error)
	GetShopByID(context.Context, uuid.UUID) (Shop, error)
	GetAlbumWatermark(context.Context, uuid.UUID) ([]byte, error)
	MarkPhotoReady(context.Context, Photo, Dimensions, int64) (bool, error)
	MarkPhotoFailed(context.Context, Photo, string) (bool, error)
	ApplyShopLogoUpload(ctx context.Context, shopID, logoID uuid.UUID) (int64, error)
	CheckPhotoForShop(ctx context.Context, shopID, photoID uuid.UUID) error
	WithAlbumRewatermarkLock(context.Context, uuid.UUID, func() error) error
	ListReadyAlbumPhotoRefs(context.Context, uuid.UUID) ([]PhotoRef, error)
	ListReadyPhotoRefs(context.Context) ([]PhotoRef, error)
	AdjustPhotoDrvSize(context.Context, uuid.UUID, int64) error
	AddShopStorageUsed(context.Context, uuid.UUID, int64) error
	BumpShopMediaRev(context.Context, uuid.UUID) error
	DeleteStaleUploads(context.Context, int32) ([]PhotoRef, error)
	FailStaleProcessing(context.Context, int32) ([]uuid.UUID, error)
	PurgeExpiredTrash(context.Context, int32) ([]ExpiredPhoto, error)
	PurgeExpiredAlbums(context.Context, int32) (int64, error)
}
