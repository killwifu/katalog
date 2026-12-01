package storefront

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type Shop struct {
	ID                 uuid.UUID
	Slug               string
	Name               string
	Description        string
	Active             bool
	Suspended          bool
	MediaRev           int32
	LogoID             uuid.NullUUID
	Contacts           []byte
	ContactPublication []byte
	Settings           []byte
}

type Album struct {
	ID           uuid.UUID
	ParentID     uuid.NullUUID
	Slug         string
	Title        string
	Description  string
	PhotoCount   int32
	CoverID      uuid.NullUUID
	HasPassword  bool
	PasswordHash *string
	Unlisted     bool
	CreatedAt    *time.Time
	UpdatedAt    *time.Time
}

type Photo struct {
	ID      uuid.UUID
	AlbumID uuid.UUID
	ShopID  uuid.UUID
	Caption string
	Width   int32
	Height  int32
	Ready   bool
}

type Tab struct {
	ID     uuid.UUID
	Title  string
	Slug   string
	System bool
}

type SectionAlbum struct {
	SectionID uuid.UUID
	Title     string
	Album     *Album
}

type Category struct {
	ID         uuid.UUID
	ParentID   uuid.NullUUID
	Title      string
	Slug       string
	AlbumCount int64
	OnHome     bool
}

type AlbumCategory struct {
	AlbumID  uuid.UUID
	Slug     string
	Position int32
}

type Lead struct {
	ShopID      uuid.UUID
	PhotoID     uuid.NullUUID
	Channel     string
	VisitorHash string
}

type Repository interface {
	ShopBySlug(context.Context, string) (Shop, error)
	ActiveShopID(context.Context, uuid.UUID) (uuid.UUID, error)
	ShopAlbums(context.Context, uuid.UUID) ([]Album, error)
	FirstReadyPhotos(context.Context, uuid.UUID) (map[uuid.UUID]uuid.UUID, error)
	AlbumCategories(context.Context, uuid.UUID) ([]AlbumCategory, error)
	Tabs(context.Context, uuid.UUID) ([]Tab, error)
	TabIDsWithAlbums(context.Context, uuid.UUID) ([]uuid.UUID, error)
	SectionAlbums(context.Context, uuid.UUID, string) ([]SectionAlbum, error)
	AlbumBySlug(context.Context, uuid.UUID, string) (Album, error)
	AlbumByID(context.Context, uuid.UUID, uuid.UUID) (Album, error)
	AlbumPhotos(ctx context.Context, albumID uuid.UUID, limit, offset int32) ([]Photo, error)
	AlbumPhotoCount(context.Context, uuid.UUID) (int64, error)
	AlbumChildren(context.Context, uuid.UUID) ([]Album, error)
	PublicPhoto(ctx context.Context, shopID, albumID, photoID uuid.UUID) (Photo, error)
	SearchFTS(context.Context, uuid.UUID, string, int32) ([]Photo, error)
	SearchTrigram(context.Context, uuid.UUID, string, int32) ([]Photo, error)
	Categories(context.Context, uuid.UUID) ([]Category, error)
	CategoryAlbums(context.Context, uuid.UUID, string) ([]Album, error)
	PhotoByID(context.Context, uuid.UUID) (Photo, error)
	ShopPhotoID(ctx context.Context, shopID, photoID uuid.UUID) (uuid.UUID, error)
	RecordLead(context.Context, Lead) error
	Sitemap(context.Context) ([]SitemapEntry, error)
	CreateRightsComplaint(context.Context, RightsComplaint) (Complaint, error)
	CreateBuyerComplaint(context.Context, BuyerComplaint) (Complaint, error)
}

type AlbumPassStore interface {
	Fingerprint(ctx context.Context, token string) (string, error)
	Save(ctx context.Context, token, fingerprint string, ttl time.Duration) error
	FailureCount(ctx context.Context, albumID uuid.UUID, ip string) int64
	RecordFailure(ctx context.Context, albumID uuid.UUID, ip string, ttl time.Duration) int64
	FailureTTL(ctx context.Context, albumID uuid.UUID, ip string) (time.Duration, error)
	ClearFailures(ctx context.Context, albumID uuid.UUID, ip string)
}
