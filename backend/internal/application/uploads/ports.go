package uploads

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrPhotoQuota    = errors.New("photo quota exceeded")
	ErrStorageQuota  = errors.New("storage quota exceeded")
	ErrAlreadyQueued = errors.New("photo left uploading")
)

type Shop struct {
	ID          uuid.UUID
	Plan        string
	Suspended   bool
	StorageUsed int64
}

type Photo struct {
	ID      uuid.UUID
	AlbumID uuid.UUID
	Status  string
	Deleted bool
}

type Limits struct {
	MaxPhotos  int64
	MaxStorage int64
}

type Repository interface {
	FindOwnedShop(ctx context.Context, ownerID, shopID uuid.UUID) (Shop, error)
	CheckAlbum(ctx context.Context, shopID, albumID uuid.UUID) error
	CreateUpload(ctx context.Context, shopID, albumID uuid.UUID, maxPhotos int64) (uuid.UUID, error)
	GetUpload(ctx context.Context, shopID, photoID uuid.UUID) (Photo, error)
	FailUpload(ctx context.Context, photoID uuid.UUID, reason string) error
	ConfirmUpload(ctx context.Context, shopID uuid.UUID, photo Photo, size, maxStorage int64, slot *AlbumSlot) error
}

type ObjectStore interface {
	PresignOriginal(ctx context.Context, shopID, photoID uuid.UUID, size int64, expiry time.Duration) (string, error)
	StatOriginal(ctx context.Context, shopID, photoID uuid.UUID) (int64, bool, error)
	DeleteOriginal(ctx context.Context, shopID, photoID uuid.UUID) error
}

type Queue interface {
	EnqueueConfirmedPhoto(context.Context, uuid.UUID) error
}
