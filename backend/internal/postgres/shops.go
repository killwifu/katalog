package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/db"
)

func projectShop(row db.Shop) catalog.Shop {
	return catalog.Shop{
		ShopRef: catalog.ShopRef{ID: row.ID, Slug: row.Slug}, OwnerID: row.OwnerID,
		Name: row.Name, Description: row.Description, Contacts: row.Contacts, Settings: row.Settings,
		Status: string(row.Status), Plan: string(row.Plan), BillingState: string(row.BillingState), StorageUsed: row.StorageUsed,
		PaidUntil: optionalTime(row.PaidUntil), TrialEndsAt: optionalTime(row.TrialEndsAt), AdminGranted: row.AdminGranted,
		SlugChangedAt: optionalTime(row.SlugChangedAt), MediaRev: row.MediaRev,
		LogoID: row.LogoID, LogoUploadID: row.LogoUploadID, ContactPublication: row.ContactPublication,
	}
}

func (s *Catalog) GetShopForOwner(ctx context.Context, shopID, ownerID uuid.UUID) (catalog.Shop, error) {
	row, err := s.q.GetShopForOwner(ctx, db.GetShopForOwnerParams{ID: shopID, OwnerID: ownerID})
	return projectShop(row), repoError(err)
}

func (s *Catalog) GetShopBySlug(ctx context.Context, slug string) (catalog.Shop, error) {
	row, err := s.q.GetShopBySlugAny(ctx, slug)
	return projectShop(row), repoError(err)
}

func (s *Catalog) GetShopByID(ctx context.Context, id uuid.UUID) (catalog.Shop, error) {
	row, err := s.q.GetShopByID(ctx, id)
	return projectShop(row), repoError(err)
}

func (s *Catalog) ListShopsByOwner(ctx context.Context, ownerID uuid.UUID) ([]catalog.Shop, error) {
	rows, err := s.q.ListShopsByOwner(ctx, ownerID)
	return projectRows(rows, err, projectShop)
}

func (s *Catalog) CreateShop(ctx context.Context, ownerID uuid.UUID, in catalog.CreateShop, maxShops int64) (catalog.Shop, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return catalog.Shop{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	if err := q.LockShopForUpload(ctx, "shops:"+ownerID.String()); err != nil {
		return catalog.Shop{}, fmt.Errorf("lock owner shops: %w", err)
	}
	count, err := q.CountShopsByOwner(ctx, ownerID)
	if err != nil {
		return catalog.Shop{}, fmt.Errorf("count shops: %w", err)
	}
	if count >= maxShops {
		return catalog.Shop{}, catalog.ErrShopLimit
	}

	row, err := q.CreateShop(ctx, db.CreateShopParams{
		OwnerID: ownerID, Slug: in.Slug, Name: in.Name,
		Description: in.Description, Contacts: in.Contacts, Settings: []byte(`{}`),
	})
	if err != nil {
		return catalog.Shop{}, catalogError(err)
	}
	if count == 0 {
		claimed, err := q.ClaimPresentationPro(ctx, ownerID)
		if err != nil {
			return catalog.Shop{}, fmt.Errorf("claim presentation trial: %w", err)
		}
		if claimed == 1 {
			row, err = q.ActivatePresentationPro(ctx, db.ActivatePresentationProParams{ID: row.ID, OwnerID: ownerID})
			if err != nil {
				return catalog.Shop{}, fmt.Errorf("activate presentation trial: %w", err)
			}
		}
	}
	err = tx.Commit(ctx)
	return projectShop(row), catalogError(err)
}

func (s *Catalog) CreateSystemTab(ctx context.Context, shopID uuid.UUID, title, slug string, order int32) error {
	_, err := s.q.CreateTab(ctx, db.CreateTabParams{ShopID: shopID, Title: title, Slug: slug, SortOrder: order, IsSystem: true})
	return err
}

func (s *Catalog) UpdateShop(ctx context.Context, current catalog.Shop, ownerID uuid.UUID, changes catalog.ShopChanges) (catalog.Shop, error) {
	row, err := s.q.UpdateShop(ctx, db.UpdateShopParams{
		ID: current.ID, OwnerID: ownerID, Name: changes.Name,
		Description: changes.Description, Contacts: changes.Contacts, Settings: changes.Settings,
		ContactPublication: changes.Consent, RevokeContactPublication: changes.RevokeConsent, ExpectedSlug: current.Slug,
	})
	return projectShop(row), repoError(err)
}

func (s *Catalog) RenameShop(ctx context.Context, shopID, ownerID uuid.UUID, slug string) (catalog.Shop, error) {
	row, err := s.q.UpdateShopSlug(ctx, db.UpdateShopSlugParams{ID: shopID, OwnerID: ownerID, Slug: slug})
	return projectShop(row), catalogError(err)
}

func (s *Catalog) GetSlugReservation(ctx context.Context, slug string, days int32) (uuid.UUID, error) {
	row, err := s.q.GetSlugReservation(ctx, db.GetSlugReservationParams{Slug: slug, Column2: days})
	return row.ShopID, repoError(err)
}

func (s *Catalog) ReserveReleasedSlug(ctx context.Context, shopID uuid.UUID, slug string) error {
	return s.q.ReserveReleasedSlug(ctx, db.ReserveReleasedSlugParams{ShopID: shopID, Slug: slug})
}

func (s *Catalog) DropSlugReservation(ctx context.Context, slug string) error {
	return s.q.DropSlugReservation(ctx, slug)
}

func (s *Catalog) GetVerifiedContactEmail(ctx context.Context, ownerID uuid.UUID) (*string, error) {
	row, err := s.q.GetUserByID(ctx, ownerID)
	if !row.EmailVerifiedAt.Valid {
		return nil, err
	}
	return row.Email, err
}

func (s *Catalog) DeleteShop(ctx context.Context, shopID, ownerID uuid.UUID) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin shop deletion: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)
	if err := CheckBillingBeforeDeletion(ctx, q, shopID); err != nil {
		return false, err
	}
	n, err := q.DeleteShop(ctx, db.DeleteShopParams{ID: shopID, OwnerID: ownerID})
	if err != nil || n == 0 {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit shop deletion: %w", err)
	}
	return true, nil
}
