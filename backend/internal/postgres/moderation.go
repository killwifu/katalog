package postgres

import (
	"context"

	"github.com/google/uuid"

	"katalog/backend/internal/application/moderation"
	"katalog/backend/internal/db"
)

type Moderation struct{ Catalog *Catalog }

func (s Moderation) ListComplaints(ctx context.Context, status string, offset int32) ([]moderation.Complaint, error) {
	rows, err := s.Catalog.q.ListComplaints(ctx, db.ListComplaintsParams{
		Status:     db.NullComplaintStatus{ComplaintStatus: db.ComplaintStatus(status), Valid: status != ""},
		OffsetRows: offset,
	})
	return projectRows(rows, err, func(row db.ListComplaintsRow) moderation.Complaint {
		return moderation.Complaint{
			ID: row.ID, ShopID: row.ShopID, PhotoID: row.PhotoID, PhotoAlbumID: row.PhotoAlbumID,
			AlbumID: row.AlbumID, ShopSlug: row.ShopSlug, Reason: row.Reason, ReporterName: row.ReporterName,
			ReporterEmail: row.ReporterEmail, ContentURL: row.ContentUrl, TargetType: row.TargetType, ReasonCode: row.ReasonCode,
			Status: string(row.Status), CreatedAt: row.CreatedAt.Time, ResolvedAt: optionalTime(row.ResolvedAt),
		}
	})
}

func (s Moderation) UpdateComplaint(ctx context.Context, id uuid.UUID, status string) (moderation.Complaint, error) {
	row, err := s.Catalog.q.SetComplaintStatus(ctx, db.SetComplaintStatusParams{ID: id, Status: db.ComplaintStatus(status)})
	return moderation.Complaint{ID: row.ID, ShopID: row.ShopID, PhotoID: row.PhotoID, Status: string(row.Status)}, repoError(err)
}

func (s Moderation) CheckComplaint(ctx context.Context, id uuid.UUID) error {
	_, err := s.Catalog.q.GetComplaint(ctx, id)
	return repoError(err)
}

func (s Moderation) Audit(ctx context.Context, a moderation.Audit) error {
	_, err := s.Catalog.q.CreateModerationLog(ctx, db.CreateModerationLogParams{
		AdminID: a.AdminID, Action: db.ModerationAction(a.Action), ComplaintID: a.ComplaintID,
		ShopID: a.ShopID, AlbumID: a.AlbumID, PhotoID: a.PhotoID, Note: a.Note,
	})
	return err
}

func moderationPhoto(row db.Photo) moderation.Photo {
	return moderation.Photo{
		ID: row.ID, ShopID: row.ShopID, AlbumID: row.AlbumID,
		Caption: row.Caption, DrvSize: row.DrvSize, Status: string(row.Status),
	}
}

func (s Moderation) GetPhoto(ctx context.Context, id uuid.UUID) (moderation.Photo, error) {
	row, err := s.Catalog.q.GetPhoto(ctx, id)
	return moderationPhoto(row), repoError(err)
}

func (s Moderation) BlockPhoto(ctx context.Context, id uuid.UUID) (moderation.Photo, error) {
	row, err := s.Catalog.q.AdminBlockPhoto(ctx, id)
	return moderationPhoto(row), repoError(err)
}

func (s Moderation) UnblockPhoto(ctx context.Context, id uuid.UUID) (moderation.Photo, error) {
	row, err := s.Catalog.q.AdminUnblockPhoto(ctx, id)
	return moderationPhoto(row), repoError(err)
}

func (s Moderation) RecountAlbumPhotos(ctx context.Context, id uuid.UUID) error {
	return s.Catalog.RecountAlbumPhotos(ctx, id)
}

func (s Moderation) AddShopStorage(ctx context.Context, id uuid.UUID, delta int64) error {
	return s.Catalog.AddShopStorage(ctx, id, delta)
}

func (s Moderation) ResetDerivativeSize(ctx context.Context, id uuid.UUID) error {
	return s.Catalog.q.ResetPhotoDerivativeSize(ctx, id)
}

func (s Moderation) SetAlbumBlocked(ctx context.Context, id uuid.UUID, blocked bool) (moderation.Album, error) {
	set := s.Catalog.q.AdminUnhideAlbum
	if blocked {
		set = s.Catalog.q.AdminHideAlbum
	}
	row, err := set(ctx, id)
	return moderation.Album{ID: row.ID, ShopID: row.ShopID, Title: row.Title}, repoError(err)
}

func (s Moderation) SetShopSuspended(ctx context.Context, id uuid.UUID, suspended bool) (moderation.Shop, error) {
	set := s.Catalog.q.AdminUnsuspendShop
	if suspended {
		set = s.Catalog.q.AdminSuspendShop
	}
	row, err := set(ctx, id)
	return moderationShop(row), repoError(err)
}

func moderationShop(row db.Shop) moderation.Shop {
	return moderation.Shop{ID: row.ID, OwnerID: row.OwnerID, Slug: row.Slug, Name: row.Name}
}

func (s Moderation) GetShop(ctx context.Context, id uuid.UUID) (moderation.Shop, error) {
	row, err := s.Catalog.q.GetShopByID(ctx, id)
	return moderationShop(row), repoError(err)
}

func (s Moderation) GetOwnerEmail(ctx context.Context, id uuid.UUID) (*string, error) {
	row, err := s.Catalog.q.GetUserByID(ctx, id)
	return row.Email, repoError(err)
}

func (s Moderation) ListFlaggedPhotos(ctx context.Context) ([]moderation.Photo, error) {
	rows, err := s.Catalog.q.ListFlaggedPhotos(ctx)
	return projectRows(rows, err, func(row db.ListFlaggedPhotosRow) moderation.Photo {
		return moderation.Photo{
			ID: row.ID, ShopID: row.ShopID, AlbumID: row.AlbumID, Caption: row.Caption,
			Status: string(row.Status), ShopSlug: row.ShopSlug,
		}
	})
}

func (s Moderation) UnflagPhoto(ctx context.Context, id uuid.UUID) error {
	return s.Catalog.q.SetPhotoFlagged(ctx, db.SetPhotoFlaggedParams{ID: id, Flagged: false})
}

func (s Moderation) Overview(ctx context.Context) (moderation.Overview, error) {
	row, err := s.Catalog.q.AdminPlatformOverview(ctx)
	return moderation.Overview(row), err
}

func (s Moderation) ListShops(ctx context.Context, limit int32, search string) ([]moderation.ShopSummary, error) {
	rows, err := s.Catalog.q.AdminListShops(ctx, db.AdminListShopsParams{ShopLimit: limit, Search: search})
	return projectRows(rows, err, func(row db.AdminListShopsRow) moderation.ShopSummary {
		return moderation.ShopSummary{
			ID: row.ID, Slug: row.Slug, Name: row.Name, Email: row.Email, Plan: string(row.Plan),
			Status: string(row.Status), BillingState: string(row.BillingState), StorageUsed: row.StorageUsed,
			Photos: row.Photos, Complaints: row.Complaints, PaidUntil: optionalTime(row.PaidUntil),
		}
	})
}
