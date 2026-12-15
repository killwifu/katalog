package moderation

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type Audit struct {
	AdminID     uuid.UUID
	Action      string
	ComplaintID uuid.NullUUID
	ShopID      uuid.NullUUID
	AlbumID     uuid.NullUUID
	PhotoID     uuid.NullUUID
	Note        string
}

type Complaint struct {
	ID            uuid.UUID
	ShopID        uuid.NullUUID
	PhotoID       uuid.NullUUID
	AlbumID       uuid.NullUUID
	PhotoAlbumID  uuid.NullUUID
	ShopSlug      *string
	Reason        string
	ReporterName  string
	ReporterEmail string
	ContentURL    string
	TargetType    *string
	ReasonCode    *string
	Status        string
	CreatedAt     time.Time
	ResolvedAt    *time.Time
}

type Photo struct {
	ID       uuid.UUID
	ShopID   uuid.UUID
	AlbumID  uuid.UUID
	Caption  string
	DrvSize  int64
	Status   string
	ShopSlug string
}

type Album struct {
	ID     uuid.UUID
	ShopID uuid.UUID
	Title  string
}

type Shop struct {
	ID      uuid.UUID
	OwnerID uuid.UUID
	Slug    string
	Name    string
}

type Overview struct {
	ActiveShops               int64
	SuspendedShops            int64
	ReadyPhotos               int64
	OpenComplaints            int64
	StorageUsed               int64
	PresentationRegistrations int64
}

type ShopSummary struct {
	ID           uuid.UUID
	Slug         string
	Name         string
	Email        *string
	Plan         string
	Status       string
	BillingState string
	StorageUsed  int64
	Photos       int64
	Complaints   int64
	PaidUntil    *time.Time
}

type Repository interface {
	ListComplaints(ctx context.Context, status string, offset int32) ([]Complaint, error)
	UpdateComplaint(ctx context.Context, id uuid.UUID, status string) (Complaint, error)
	CheckComplaint(context.Context, uuid.UUID) error
	Audit(context.Context, Audit) error
	GetPhoto(context.Context, uuid.UUID) (Photo, error)
	BlockPhoto(context.Context, uuid.UUID) (Photo, error)
	UnblockPhoto(context.Context, uuid.UUID) (Photo, error)
	RecountAlbumPhotos(context.Context, uuid.UUID) error
	AddShopStorage(context.Context, uuid.UUID, int64) error
	ResetDerivativeSize(context.Context, uuid.UUID) error
	SetAlbumBlocked(context.Context, uuid.UUID, bool) (Album, error)
	SetShopSuspended(context.Context, uuid.UUID, bool) (Shop, error)
	GetShop(context.Context, uuid.UUID) (Shop, error)
	GetOwnerEmail(context.Context, uuid.UUID) (*string, error)
	ListFlaggedPhotos(context.Context) ([]Photo, error)
	UnflagPhoto(context.Context, uuid.UUID) error
	Overview(context.Context) (Overview, error)
	ListShops(ctx context.Context, limit int32, search string) ([]ShopSummary, error)
}
