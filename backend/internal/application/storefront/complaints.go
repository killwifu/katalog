package storefront

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/notification"
)

type RightsComplaintInput struct {
	URL           string
	ReporterName  string
	ReporterEmail string
	Reason        string
}

type RightsComplaint struct {
	RightsComplaintInput
	ShopID  uuid.NullUUID
	PhotoID uuid.NullUUID
}

type BuyerComplaintInput struct {
	Target     string
	TargetKey  string
	Reason     string
	Comment    string
	AlbumToken string
}

type BuyerComplaint struct {
	ShopID     uuid.UUID
	AlbumID    uuid.NullUUID
	PhotoID    uuid.NullUUID
	Target     string
	ReasonCode string
	Comment    string
	ContentURL string
}

type Complaint struct {
	ID     uuid.UUID
	Status string
}

func (s *Service) CreateRightsComplaint(ctx context.Context, in RightsComplaintInput) (Complaint, error) {
	in.URL = strings.TrimSpace(in.URL)
	in.Reason = strings.TrimSpace(in.Reason)
	in.ReporterName = strings.TrimSpace(in.ReporterName)
	in.ReporterEmail = strings.TrimSpace(in.ReporterEmail)
	u := rightsComplaintURL(in.URL)
	if u == nil {
		return Complaint{}, invalid("invalid_url", "url must be an http(s) link of 1-1000 characters")
	}
	if n := len([]rune(in.Reason)); n < 10 || n > 5000 {
		return Complaint{}, invalid("invalid_reason", "reason must be 10-5000 characters")
	}
	if n := len([]rune(in.ReporterName)); n == 0 || n > 200 {
		return Complaint{}, invalid("invalid_name", "reporter_name must be 1-200 characters")
	}
	if _, err := mail.ParseAddress(in.ReporterEmail); err != nil {
		return Complaint{}, invalid("invalid_email", "reporter_email must be a valid email")
	}
	shopID, photoID := s.rightsComplaintTarget(ctx, u.Path)
	complaint, err := s.Repository.CreateRightsComplaint(ctx, RightsComplaint{
		RightsComplaintInput: in, ShopID: shopID, PhotoID: photoID,
	})
	if err != nil {
		return Complaint{}, fmt.Errorf("create complaint: %w", err)
	}
	s.notifyComplaint(ctx, "вуад: новая жалоба на контент",
		fmt.Sprintf("Поступила жалоба %s.\n\nСсылка: %s\nЗаявитель: %s <%s>\n\nПретензия:\n%s\n\n"+
			"Открыть админ-зону: %s/app/admin",
			complaint.ID, in.URL, in.ReporterName, in.ReporterEmail, in.Reason, s.SiteURL))
	return complaint, nil
}

func rightsComplaintURL(raw string) *url.URL {
	if raw == "" || len([]rune(raw)) > 1000 {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") {
		return nil
	}
	return u
}

// rightsComplaintTarget links any recognizable derivative or storefront.
// A complaint is accepted even when we cannot match the URL to a record.
func (s *Service) rightsComplaintTarget(ctx context.Context, path string) (uuid.NullUUID, uuid.NullUUID) {
	segs := strings.Split(strings.Trim(path, "/"), "/")
	if n := len(segs); n >= 3 && strings.HasSuffix(segs[n-1], ".webp") {
		if pid, err := uuid.Parse(segs[n-2]); err == nil {
			if photo, err := s.Repository.PhotoByID(ctx, pid); err == nil {
				return uuid.NullUUID{UUID: photo.ShopID, Valid: true}, uuid.NullUUID{UUID: photo.ID, Valid: true}
			}
		}
	}
	if segs[0] != "" {
		if shop, err := s.Repository.ShopBySlug(ctx, segs[0]); err == nil {
			return uuid.NullUUID{UUID: shop.ID, Valid: true}, uuid.NullUUID{}
		}
	}
	return uuid.NullUUID{}, uuid.NullUUID{}
}

var buyerComplaintReasons = map[string]string{
	"prohibited":  "Запрещённые товары",
	"violence":    "Насилие или жестокость",
	"adult":       "Контент 18+",
	"fraud":       "Мошенничество",
	"counterfeit": "Подделка или нарушение прав",
	"hate":        "Оскорбления или ненависть",
	"spam":        "Спам",
	"other":       "Другое",
}

var buyerComplaintTargets = map[string]string{"shop": "витрину", "album": "альбом", "photo": "фото"}

type BuyerComplaintShop struct {
	id   uuid.UUID
	slug string
}

// PrepareBuyerComplaint resolves storefront availability before the transport reads the report.
func (s *Service) PrepareBuyerComplaint(ctx context.Context, slug string) (BuyerComplaintShop, error) {
	shop, err := s.findShop(ctx, slug)
	if err != nil {
		return BuyerComplaintShop{}, err
	}
	return BuyerComplaintShop{id: shop.ID, slug: shop.Slug}, nil
}

func (s *Service) CreateBuyerComplaint(ctx context.Context, shop BuyerComplaintShop, in BuyerComplaintInput) (Complaint, error) {
	in.Comment = strings.TrimSpace(in.Comment)
	target, ok := buyerComplaintTargets[in.Target]
	if !ok {
		return Complaint{}, invalid("invalid_target", "target must be one of: shop, album, photo")
	}
	reason, ok := buyerComplaintReasons[in.Reason]
	if !ok {
		return Complaint{}, invalid("invalid_reason", "reason must be one of the listed codes")
	}
	if len([]rune(in.Comment)) > 500 {
		return Complaint{}, invalid("invalid_comment", "comment must be at most 500 characters")
	}
	if in.Reason == "other" && in.Comment == "" {
		return Complaint{}, invalid("comment_required", "comment is required for reason other")
	}

	params := BuyerComplaint{
		ShopID: shop.id, Target: in.Target, ReasonCode: in.Reason, Comment: in.Comment,
		ContentURL: fmt.Sprintf("%s/%s", s.SiteURL, url.PathEscape(shop.slug)),
	}
	if in.Target != "shop" {
		if err := s.setBuyerComplaintTarget(ctx, &params, in.TargetKey, in.AlbumToken); err != nil {
			return Complaint{}, err
		}
	}

	complaint, err := s.Repository.CreateBuyerComplaint(ctx, params)
	if err != nil {
		return Complaint{}, fmt.Errorf("create buyer complaint: %w", err)
	}
	s.notifyComplaint(ctx, "вуад: жалоба покупателя на "+target,
		fmt.Sprintf("Поступила жалоба %s.\n\nСсылка: %s\nПричина: %s\n\nКомментарий:\n%s\n\n"+
			"Открыть админ-зону: %s/app/admin",
			complaint.ID, params.ContentURL, reason, in.Comment, s.SiteURL))
	return complaint, nil
}

func (s *Service) setBuyerComplaintTarget(ctx context.Context, params *BuyerComplaint, key, token string) error {
	id, err := uuid.Parse(key)
	if err != nil {
		return notFound(params.Target)
	}
	albumID := id
	if params.Target == "photo" {
		photo, err := s.Repository.PhotoByID(ctx, id)
		if errors.Is(err, application.ErrNotFound) || (err == nil && (photo.ShopID != params.ShopID || !photo.Ready)) {
			return notFound(params.Target)
		}
		if err != nil {
			return fmt.Errorf("load complaint photo: %w", err)
		}
		albumID = photo.AlbumID
		params.PhotoID = uuid.NullUUID{UUID: photo.ID, Valid: true}
	}
	album, err := s.Repository.AlbumByID(ctx, params.ShopID, albumID)
	if errors.Is(err, application.ErrNotFound) {
		return notFound(params.Target)
	}
	if err != nil {
		return fmt.Errorf("load complaint album: %w", err)
	}
	if params.PhotoID.Valid {
		lock, err := s.albumLock(ctx, params.ShopID, album)
		if err != nil {
			return fmt.Errorf("load complaint album lock: %w", err)
		}
		if lock.PasswordHash != nil && !s.albumUnlocked(ctx, token, lock) {
			return notFound(params.Target)
		}
	}
	params.AlbumID = uuid.NullUUID{UUID: album.ID, Valid: true}
	params.ContentURL += "/" + url.PathEscape(album.Slug)
	if params.PhotoID.Valid {
		params.ContentURL += "?p=" + params.PhotoID.UUID.String()
	}
	return nil
}

func (s *Service) notifyComplaint(ctx context.Context, subject, text string) {
	if s.AdminEmail == "" {
		return
	}
	if err := s.Notify.Send(ctx, notification.Message{To: s.AdminEmail, Subject: subject, Text: text}); err != nil {
		s.Log.Error("enqueue email failed", "to", s.AdminEmail, "error", err)
	}
}
