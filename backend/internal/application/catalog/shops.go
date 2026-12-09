package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/contactpublication"
)

type Shop struct {
	ShopRef
	OwnerID            uuid.UUID
	Name               string
	Description        string
	Contacts           []byte
	Settings           []byte
	Status             string
	Plan               string
	BillingState       string
	StorageUsed        int64
	PaidUntil          *time.Time
	TrialEndsAt        *time.Time
	AdminGranted       bool
	SlugChangedAt      *time.Time
	MediaRev           int32
	LogoID             uuid.NullUUID
	LogoUploadID       uuid.NullUUID
	ContactPublication []byte
}

type ShopRepository interface {
	GetShopForOwner(ctx context.Context, shopID, ownerID uuid.UUID) (Shop, error)
	GetShopBySlug(context.Context, string) (Shop, error)
	GetShopByID(context.Context, uuid.UUID) (Shop, error)
	ListShopsByOwner(context.Context, uuid.UUID) ([]Shop, error)
	CreateShop(ctx context.Context, ownerID uuid.UUID, input CreateShop, maxShops int64) (Shop, error)
	CreateSystemTab(ctx context.Context, shopID uuid.UUID, title, slug string, sortOrder int32) error
	UpdateShop(ctx context.Context, current Shop, ownerID uuid.UUID, update ShopChanges) (Shop, error)
	RenameShop(ctx context.Context, shopID, ownerID uuid.UUID, slug string) (Shop, error)
	GetSlugReservation(ctx context.Context, slug string, days int32) (uuid.UUID, error)
	ReserveReleasedSlug(ctx context.Context, shopID uuid.UUID, slug string) error
	DropSlugReservation(ctx context.Context, slug string) error
	GetVerifiedContactEmail(ctx context.Context, ownerID uuid.UUID) (*string, error)
	DeleteShop(ctx context.Context, shopID, ownerID uuid.UUID) (bool, error)
}

type Shops struct {
	Repository   ShopRepository
	Notifier     Notifier
	PurgeStorage func(context.Context, uuid.UUID, []uuid.UUID) error
	Log          *slog.Logger
	SiteURL      string
	ConsentText  string
}

type CreateShop struct {
	Slug        string
	Name        string
	Description string
	Contacts    json.RawMessage
}

type EditShop struct {
	Slug               *string
	Name               *string
	Description        *string
	Contacts           json.RawMessage
	Settings           json.RawMessage
	ContactPublication *ContactConsent
}

type ShopChanges struct {
	Name          *string
	Description   *string
	Contacts      []byte
	Settings      []byte
	Consent       []byte
	RevokeConsent bool
}

const (
	maxShopDescription = 1000
	maxShopsPerOwner   = 5
	slugChangeCooldown = 180 * 24 * time.Hour
)

var ErrShopLimit = errors.New("owner shop limit reached")

func (s *Shops) Owned(ctx context.Context, shopID, ownerID uuid.UUID) (Shop, error) {
	out, err := s.Repository.GetShopForOwner(ctx, shopID, ownerID)
	if errors.Is(err, application.ErrNotFound) {
		return Shop{}, notFound("shop not found")
	}
	return out, err
}

func (s *Shops) List(ctx context.Context, ownerID uuid.UUID) ([]Shop, error) {
	return s.Repository.ListShopsByOwner(ctx, ownerID)
}

func validateShopName(name string) error {
	if name == "" || utf8.RuneCountInString(name) > 200 {
		return invalid("invalid_name", "name must be 1-200 characters")
	}
	return nil
}

func validateShopDescription(description string) error {
	if utf8.RuneCountInString(description) > maxShopDescription {
		return invalid("invalid_description", fmt.Sprintf("description must be at most %d characters", maxShopDescription))
	}
	return nil
}

func takenSlug() error { return conflict("slug_taken", "this slug is already taken") }

func (s *Shops) checkReservation(ctx context.Context, slug string, shopID uuid.UUID) error {
	id, err := s.Repository.GetSlugReservation(ctx, slug, slugReservationDays)
	if errors.Is(err, application.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check slug reservation: %w", err)
	}
	if id != shopID {
		return takenSlug()
	}
	return nil
}

func (s *Shops) Create(ctx context.Context, ownerID uuid.UUID, input CreateShop) (Shop, error) {
	input.Slug = strings.ToLower(strings.TrimSpace(input.Slug))
	input.Name = strings.TrimSpace(input.Name)
	if code, message := ValidateShopSlug(input.Slug); code != "" {
		return Shop{}, invalid(code, message)
	}
	if err := s.checkReservation(ctx, input.Slug, uuid.Nil); err != nil {
		return Shop{}, err
	}
	if err := validateShopName(input.Name); err != nil {
		return Shop{}, err
	}
	if err := validateShopDescription(input.Description); err != nil {
		return Shop{}, err
	}
	if len(input.Contacts) == 0 {
		input.Contacts = json.RawMessage(`{}`)
	}
	if code, message := validateContacts(input.Contacts); code != "" {
		return Shop{}, invalid(code, message)
	}

	shop, err := s.Repository.CreateShop(ctx, ownerID, input, maxShopsPerOwner)
	if errors.Is(err, ErrDuplicate) {
		return Shop{}, takenSlug()
	}
	if errors.Is(err, ErrShopLimit) {
		return Shop{}, conflict("shop_limit", fmt.Sprintf("one account holds at most %d shops", maxShopsPerOwner))
	}
	if err != nil {
		return Shop{}, err
	}
	for i, tab := range []struct{ title, slug string }{
		{"Главная", "home"}, {"Альбомы", "albums"}, {"Контакты", "contacts"},
	} {
		if err := s.Repository.CreateSystemTab(ctx, shop.ID, tab.title, tab.slug, int32(i)); err != nil {
			s.Log.Warn("create system tab", "shop_id", shop.ID, "slug", tab.slug, "error", err)
		}
	}
	// The storefront may have cached a 404 for this newly claimed address.
	s.Notifier.Shop(shop.Slug)
	return shop, nil
}

func (s *Shops) Edit(ctx context.Context, ownerID uuid.UUID, current Shop, input EditShop, clientIP string) (Shop, error) {
	if input.Name != nil {
		value := strings.TrimSpace(*input.Name)
		if err := validateShopName(value); err != nil {
			return Shop{}, err
		}
		input.Name = &value
	}
	if input.Description != nil {
		if err := validateShopDescription(*input.Description); err != nil {
			return Shop{}, err
		}
	}
	if string(input.Contacts) == "null" {
		input.Contacts = nil
	}
	if code, message := validateContacts(input.Contacts); code != "" {
		return Shop{}, invalid(code, message)
	}
	if string(input.Settings) == "null" {
		input.Settings = nil
	}
	if input.Settings != nil {
		if message := validateSettings(input.Settings); message != "" {
			return Shop{}, invalid("invalid_settings", message)
		}
		if err := WatermarkChange(current.Plan, current.Settings, input.Settings, true); err != nil {
			return Shop{}, err
		}
	}
	consent, revoke, err := s.prepareConsent(ctx, ownerID, current.Slug, input, clientIP)
	if err != nil {
		return Shop{}, err
	}
	updated, err := s.Repository.UpdateShop(ctx, current, ownerID, ShopChanges{
		Name: input.Name, Description: input.Description, Contacts: input.Contacts,
		Settings: input.Settings, Consent: consent, RevokeConsent: revoke,
	})
	if errors.Is(err, application.ErrNotFound) {
		if consent != nil {
			return Shop{}, contactScopeChanged()
		}
		return Shop{}, notFound("shop not found")
	}
	if err != nil {
		return Shop{}, err
	}

	// Settings are already committed when the address change is attempted.
	if input.Slug != nil && *input.Slug != updated.Slug {
		renamed, err := s.rename(ctx, updated, ownerID, *input.Slug)
		if err != nil {
			s.Notifier.Shop(updated.Slug)
			return Shop{}, err
		}
		updated = renamed
	}
	s.Notifier.Shop(updated.Slug)
	return updated, nil
}

func SlugChangeableAt(changed *time.Time, now time.Time) *time.Time {
	if changed != nil {
		if next := changed.Add(slugChangeCooldown); now.Before(next) {
			return &next
		}
	}
	return nil
}

func (s *Shops) rename(ctx context.Context, shop Shop, ownerID uuid.UUID, raw string) (Shop, error) {
	slug := strings.ToLower(strings.TrimSpace(raw))
	if code, message := ValidateShopSlug(slug); code != "" {
		return Shop{}, invalid(code, message)
	}
	if next := SlugChangeableAt(shop.SlugChangedAt, time.Now()); next != nil {
		return Shop{}, conflict("slug_change_too_soon",
			"адрес можно менять не чаще раза в полгода: следующая смена после "+next.Format("02.01.2006"))
	}
	if err := s.checkReservation(ctx, slug, shop.ID); err != nil {
		return Shop{}, err
	}
	renamed, err := s.Repository.RenameShop(ctx, shop.ID, ownerID, slug)
	if errors.Is(err, ErrDuplicate) {
		return Shop{}, takenSlug()
	}
	if err != nil {
		return Shop{}, fmt.Errorf("update shop slug: %w", err)
	}

	if err := s.Repository.ReserveReleasedSlug(ctx, shop.ID, shop.Slug); err != nil {
		s.Log.Error("reserve released slug", "slug", shop.Slug, "error", err)
	}
	if err := s.Repository.DropSlugReservation(ctx, slug); err != nil {
		s.Log.Error("drop slug reservation", "slug", slug, "error", err)
	}
	s.Notifier.Shop(shop.Slug)
	return renamed, nil
}

func (s *Shops) Delete(ctx context.Context, shop ShopRef, ownerID uuid.UUID) error {
	deleted, err := s.Repository.DeleteShop(ctx, shop.ID, ownerID)
	if err != nil {
		return err
	}
	if !deleted {
		return notFound("shop not found")
	}
	if err := s.PurgeStorage(ctx, shop.ID, nil); err != nil {
		s.Log.Error("purge: enqueue failed", "shop_id", shop.ID, "error", err)
	}
	s.Notifier.Shop(shop.Slug)
	return nil
}

func (s *Shops) CheckSlug(ctx context.Context, ownerID uuid.UUID, raw string) (string, error) {
	slug := strings.ToLower(strings.TrimSpace(raw))
	if code, _ := ValidateShopSlug(slug); code != "" {
		return code, nil
	}
	shop, err := s.Repository.GetShopBySlug(ctx, slug)
	if err == nil {
		return slugAvailability(ownerID, shop.OwnerID), nil
	}
	if !errors.Is(err, application.ErrNotFound) {
		return "", err
	}
	shopID, err := s.Repository.GetSlugReservation(ctx, slug, slugReservationDays)
	if errors.Is(err, application.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("check slug reservation: %w", err)
	}
	shop, err = s.Repository.GetShopByID(ctx, shopID)
	if err != nil {
		return slugAvailability(ownerID, uuid.Nil), nil
	}
	return slugAvailability(ownerID, shop.OwnerID), nil
}

func slugAvailability(user, owner uuid.UUID) string {
	if user == owner {
		return ""
	}
	return "slug_taken"
}

func (s *Shops) ContactState(shop Shop) contactpublication.State {
	version := contactpublication.DocumentVersion(s.ConsentText)
	return contactpublication.ReadState(shop.ContactPublication, version, contactpublication.ShopURL(s.SiteURL, shop.Slug))
}

func (s *Shops) ConsentDocument() (version, text string, err error) {
	version = contactpublication.DocumentVersion(s.ConsentText)
	if version == "" {
		return "", "", notFound("contact consent document is not available")
	}
	return version, s.ConsentText, nil
}
