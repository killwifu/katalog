package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"katalog/backend/internal/application/storefront"
	"katalog/backend/internal/db"
)

type Storefront struct{ q *db.Queries }

func NewStorefront(pool *pgxpool.Pool) *Storefront {
	return &Storefront{q: db.New(pool)}
}

func (s *Storefront) ShopBySlug(ctx context.Context, slug string) (storefront.Shop, error) {
	row, err := s.q.GetShopBySlugAny(ctx, slug)
	return storefront.Shop{
		ID: row.ID, Slug: row.Slug, Name: row.Name, Description: row.Description,
		Active: row.Status == db.ShopStatusActive, Suspended: row.BillingState == db.BillingStateSuspended,
		MediaRev: row.MediaRev, LogoID: row.LogoID, Contacts: row.Contacts,
		ContactPublication: row.ContactPublication, Settings: row.Settings,
	}, repoError(err)
}

func (s *Storefront) ActiveShopID(ctx context.Context, id uuid.UUID) (uuid.UUID, error) {
	row, err := s.q.GetActiveShopByID(ctx, id)
	return row.ID, repoError(err)
}

func (s *Storefront) ShopAlbums(ctx context.Context, shopID uuid.UUID) ([]storefront.Album, error) {
	rows, err := s.q.ListPublicAlbums(ctx, shopID)
	return projectRows(rows, err, func(row db.ListPublicAlbumsRow) storefront.Album {
		return storefront.Album{ID: row.ID, ParentID: row.ParentID, Slug: row.Slug, Title: row.Title,
			PhotoCount: row.PhotoCount, HasPassword: row.HasPassword, CoverID: row.CoverID,
			CreatedAt: publicTime(row.CreatedAt)}
	})
}

func (s *Storefront) FirstReadyPhotos(ctx context.Context, shopID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	rows, err := s.q.ListFirstReadyPhotos(ctx, shopID)
	if err != nil {
		return nil, repoError(err)
	}
	out := make(map[uuid.UUID]uuid.UUID, len(rows))
	for _, row := range rows {
		out[row.AlbumID] = row.ID
	}
	return out, nil
}

func (s *Storefront) AlbumCategories(ctx context.Context, shopID uuid.UUID) ([]storefront.AlbumCategory, error) {
	rows, err := s.q.ListPublicAlbumCategorySlugs(ctx, shopID)
	return projectRows(rows, err, func(row db.ListPublicAlbumCategorySlugsRow) storefront.AlbumCategory {
		return storefront.AlbumCategory{AlbumID: row.AlbumID, Slug: row.Slug, Position: row.SortOrder}
	})
}

func (s *Storefront) Tabs(ctx context.Context, shopID uuid.UUID) ([]storefront.Tab, error) {
	rows, err := s.q.ListTabsByShop(ctx, shopID)
	return projectRows(rows, err, func(row db.Tab) storefront.Tab {
		return storefront.Tab{ID: row.ID, Title: row.Title, Slug: row.Slug, System: row.IsSystem}
	})
}

func (s *Storefront) TabIDsWithAlbums(ctx context.Context, shopID uuid.UUID) ([]uuid.UUID, error) {
	ids, err := s.q.ListTabsWithVisibleAlbums(ctx, shopID)
	return ids, repoError(err)
}

func (s *Storefront) SectionAlbums(ctx context.Context, shopID uuid.UUID, tabSlug string) ([]storefront.SectionAlbum, error) {
	rows, err := s.q.ListPublicSectionAlbums(ctx, db.ListPublicSectionAlbumsParams{ShopID: shopID, Slug: tabSlug})
	return projectRows(rows, err, func(row db.ListPublicSectionAlbumsRow) storefront.SectionAlbum {
		section := storefront.SectionAlbum{SectionID: row.SectionID, Title: row.SectionTitle}
		if row.ID.Valid {
			album := storefront.Album{
				ID: row.ID.UUID, ParentID: row.ParentID, HasPassword: row.PasswordHash != nil, CoverID: row.CoverID,
			}
			if row.Title != nil {
				album.Title = *row.Title
			}
			if row.Slug != nil {
				album.Slug = *row.Slug
			}
			if row.PhotoCount.Valid {
				album.PhotoCount = row.PhotoCount.Int32
			}
			section.Album = &album
		}
		return section
	})
}

func (s *Storefront) AlbumByID(ctx context.Context, shopID, albumID uuid.UUID) (storefront.Album, error) {
	row, err := s.q.GetPublicAlbum(ctx, db.GetPublicAlbumParams{
		ShopID: shopID, ID: uuid.NullUUID{UUID: albumID, Valid: true},
	})
	return publicAlbum(row), repoError(err)
}

func (s *Storefront) AlbumBySlug(ctx context.Context, shopID uuid.UUID, slug string) (storefront.Album, error) {
	row, err := s.q.GetPublicAlbum(ctx, db.GetPublicAlbumParams{ShopID: shopID, Slug: &slug})
	return publicAlbum(row), repoError(err)
}

func publicAlbum(row db.Album) storefront.Album {
	return storefront.Album{ID: row.ID, ParentID: row.ParentID, Slug: row.Slug, Title: row.Title,
		Description: row.Description, PhotoCount: row.PhotoCount, PasswordHash: row.PasswordHash,
		HasPassword: row.PasswordHash != nil, Unlisted: row.Status == db.AlbumStatusUnlisted,
		UpdatedAt: publicTime(row.UpdatedAt)}
}

func publicTime(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	return &value.Time
}

func (s *Storefront) AlbumPhotos(ctx context.Context, albumID uuid.UUID, limit, offset int32) ([]storefront.Photo, error) {
	rows, err := s.q.ListPublicPhotos(ctx, db.ListPublicPhotosParams{AlbumID: albumID, Limit: limit, Offset: offset})
	return projectRows(rows, err, publicPhoto)
}

func (s *Storefront) AlbumPhotoCount(ctx context.Context, albumID uuid.UUID) (int64, error) {
	count, err := s.q.CountPublicPhotos(ctx, albumID)
	return count, repoError(err)
}

func (s *Storefront) AlbumChildren(ctx context.Context, albumID uuid.UUID) ([]storefront.Album, error) {
	rows, err := s.q.ListPublicChildAlbums(ctx, uuid.NullUUID{UUID: albumID, Valid: true})
	return projectRows(rows, err, func(row db.ListPublicChildAlbumsRow) storefront.Album {
		return storefront.Album{ID: row.ID, Slug: row.Slug, Title: row.Title,
			PhotoCount: row.PhotoCount, HasPassword: row.HasPassword, CoverID: row.CoverID}
	})
}

func (s *Storefront) PublicPhoto(ctx context.Context, shopID, albumID, photoID uuid.UUID) (storefront.Photo, error) {
	row, err := s.q.GetPublicPhoto(ctx, db.GetPublicPhotoParams{ID: photoID, AlbumID: albumID, ShopID: shopID})
	return publicPhoto(row), repoError(err)
}

func publicPhoto(row db.Photo) storefront.Photo {
	return storefront.Photo{ID: row.ID, AlbumID: row.AlbumID, ShopID: row.ShopID, Caption: row.Caption,
		Width: row.Width, Height: row.Height, Ready: row.Status == db.PhotoStatusReady && !row.DeletedAt.Valid}
}

func (s *Storefront) SearchFTS(ctx context.Context, shopID uuid.UUID, query string, limit int32) ([]storefront.Photo, error) {
	rows, err := s.q.SearchPhotosFTS(ctx, db.SearchPhotosFTSParams{ShopID: shopID, WebsearchToTsquery: query, Limit: limit})
	return projectRows(rows, err, func(row db.SearchPhotosFTSRow) storefront.Photo {
		return storefront.Photo{ID: row.ID, AlbumID: row.AlbumID, ShopID: row.ShopID,
			Caption: row.Caption, Width: row.Width, Height: row.Height, Ready: true}
	})
}

func (s *Storefront) SearchTrigram(ctx context.Context, shopID uuid.UUID, query string, limit int32) ([]storefront.Photo, error) {
	rows, err := s.q.SearchPhotosTrgm(ctx, db.SearchPhotosTrgmParams{ShopID: shopID, WordSimilarity: query, Limit: limit})
	return projectRows(rows, err, func(row db.SearchPhotosTrgmRow) storefront.Photo {
		return storefront.Photo{ID: row.ID, AlbumID: row.AlbumID, ShopID: row.ShopID,
			Caption: row.Caption, Width: row.Width, Height: row.Height, Ready: true}
	})
}

func (s *Storefront) Categories(ctx context.Context, shopID uuid.UUID) ([]storefront.Category, error) {
	rows, err := s.q.ListPublicCategories(ctx, shopID)
	return projectRows(rows, err, func(row db.ListPublicCategoriesRow) storefront.Category {
		return storefront.Category{ID: row.ID, ParentID: row.ParentID, Title: row.Title,
			Slug: row.Slug, AlbumCount: row.AlbumCount, OnHome: row.OnHome}
	})
}

func (s *Storefront) CategoryAlbums(ctx context.Context, shopID uuid.UUID, slug string) ([]storefront.Album, error) {
	rows, err := s.q.ListPublicAlbumsByCategory(ctx, db.ListPublicAlbumsByCategoryParams{ShopID: shopID, Slug: slug})
	return projectRows(rows, err, publicAlbum)
}

func (s *Storefront) PhotoByID(ctx context.Context, id uuid.UUID) (storefront.Photo, error) {
	row, err := s.q.GetPhoto(ctx, id)
	return publicPhoto(row), repoError(err)
}

func (s *Storefront) ShopPhotoID(ctx context.Context, shopID, photoID uuid.UUID) (uuid.UUID, error) {
	row, err := s.q.GetPhotoForShop(ctx, db.GetPhotoForShopParams{ID: photoID, ShopID: shopID})
	return row.ID, repoError(err)
}

func (s *Storefront) RecordLead(ctx context.Context, lead storefront.Lead) error {
	return s.q.CreateLeadClick(ctx, db.CreateLeadClickParams{ShopID: lead.ShopID, PhotoID: lead.PhotoID,
		Channel: db.LeadChannel(lead.Channel), VisitorHash: lead.VisitorHash})
}

func (s *Storefront) Sitemap(ctx context.Context) ([]storefront.SitemapEntry, error) {
	rows, err := s.q.ListActiveShopSlugs(ctx)
	return projectRows(rows, err, func(row db.ListActiveShopSlugsRow) storefront.SitemapEntry {
		return storefront.SitemapEntry{Slug: row.Slug, UpdatedAt: row.UpdatedAt.Time}
	})
}

func (s *Storefront) CreateRightsComplaint(ctx context.Context, complaint storefront.RightsComplaint) (storefront.Complaint, error) {
	row, err := s.q.CreateComplaint(ctx, db.CreateComplaintParams{ShopID: complaint.ShopID, PhotoID: complaint.PhotoID,
		Reason: complaint.Reason, ReporterName: complaint.ReporterName, ReporterEmail: complaint.ReporterEmail,
		ContentUrl: complaint.URL})
	return storefront.Complaint{ID: row.ID, Status: string(row.Status)}, repoError(err)
}

func (s *Storefront) CreateBuyerComplaint(ctx context.Context, complaint storefront.BuyerComplaint) (storefront.Complaint, error) {
	row, err := s.q.CreateBuyerComplaint(ctx, db.CreateBuyerComplaintParams{
		ShopID:  uuid.NullUUID{UUID: complaint.ShopID, Valid: true},
		AlbumID: complaint.AlbumID, PhotoID: complaint.PhotoID, TargetType: &complaint.Target,
		ReasonCode: &complaint.ReasonCode, Reason: complaint.Comment, ContentUrl: complaint.ContentURL,
	})
	return storefront.Complaint{ID: row.ID, Status: string(row.Status)}, repoError(err)
}
