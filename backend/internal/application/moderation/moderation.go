// Package moderation implements complaint review and content restrictions.
package moderation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/imagingmeta"
	"katalog/backend/internal/notification"
)

type Service struct {
	Repository Repository
	Media      interface {
		RemoveDerivatives(context.Context, uuid.UUID, uuid.UUID, []int) error
	}
	Notifier  interface{ Shop(string) }
	Mail      notification.Sender
	Reprocess func(context.Context, uuid.UUID) error
	SiteURL   string
	Log       *slog.Logger
}

func badRequest(code, message string) error {
	return &application.Problem{Kind: application.Invalid, Code: code, Message: message}
}

func missing(message string) error {
	return &application.Problem{Kind: application.NotFound, Code: "not_found", Message: message}
}

func validStatus(status string) bool {
	switch status {
	case "open", "in_review", "resolved", "rejected":
		return true
	}
	return false
}

func invalidStatus() error {
	return badRequest("invalid_status", "status must be one of: open, in_review, resolved, rejected")
}

func (s *Service) ListComplaints(ctx context.Context, status string, page int) ([]Complaint, error) {
	if status != "" && !validStatus(status) {
		return nil, invalidStatus()
	}
	return s.Repository.ListComplaints(ctx, status, int32((page-1)*200))
}

func (s *Service) UpdateComplaint(ctx context.Context, adminID, complaintID uuid.UUID, status string) (Complaint, error) {
	if !validStatus(status) {
		return Complaint{}, invalidStatus()
	}
	item, err := s.Repository.UpdateComplaint(ctx, complaintID, status)
	if errors.Is(err, application.ErrNotFound) {
		return Complaint{}, missing("complaint not found")
	}
	if err != nil {
		return Complaint{}, err
	}
	s.audit(ctx, Audit{
		AdminID: adminID, Action: "complaint_status", ComplaintID: validID(item.ID),
		ShopID: item.ShopID, PhotoID: item.PhotoID, Note: "status: " + item.Status,
	})
	return item, nil
}

type Action struct {
	ComplaintID string
	Note        string
}

func validID(id uuid.UUID) uuid.NullUUID { return uuid.NullUUID{UUID: id, Valid: true} }

func (s *Service) prepareAudit(ctx context.Context, adminID uuid.UUID, action string, req Action) (Audit, error) {
	out := Audit{AdminID: adminID, Action: action, Note: req.Note}
	if req.ComplaintID == "" {
		return out, nil
	}
	id, err := uuid.Parse(req.ComplaintID)
	if err != nil {
		return Audit{}, badRequest("invalid_complaint", "complaint_id must be a UUID")
	}
	if err := s.Repository.CheckComplaint(ctx, id); err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return Audit{}, badRequest("invalid_complaint", "complaint not found")
		}
		return Audit{}, fmt.Errorf("load complaint: %w", err)
	}
	out.ComplaintID = validID(id)
	return out, nil
}

func (s *Service) BlockPhoto(ctx context.Context, adminID, id uuid.UUID, req Action) error {
	audit, err := s.prepareAudit(ctx, adminID, "block_photo", req)
	if err != nil {
		return err
	}
	if _, err := s.Repository.GetPhoto(ctx, id); err != nil {
		if errors.Is(err, application.ErrNotFound) {
			return missing("photo not found")
		}
		return fmt.Errorf("load photo: %w", err)
	}
	// The freshly updated row has the byte count if processing finished in
	// the meantime. An already blocked photo needs no repeated effects.
	photo, err := s.Repository.BlockPhoto(ctx, id)
	if errors.Is(err, application.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.Repository.RecountAlbumPhotos(ctx, photo.AlbumID); err != nil {
		s.Log.Error("block: recount album photos failed", "error", err)
	}
	if err := s.Media.RemoveDerivatives(ctx, photo.ShopID, photo.ID, imagingmeta.DerivativeSizes()); err != nil {
		s.Log.Error("block: remove derivatives failed", "photo_id", photo.ID, "error", err)
	}
	if photo.DrvSize > 0 {
		if err := s.Repository.AddShopStorage(ctx, photo.ShopID, -photo.DrvSize); err != nil {
			s.Log.Error("block: release derivative bytes failed", "error", err)
		}
		if err := s.Repository.ResetDerivativeSize(ctx, photo.ID); err != nil {
			s.Log.Error("block: reset drv_size failed", "error", err)
		}
	}
	audit.ShopID, audit.AlbumID, audit.PhotoID = validID(photo.ShopID), validID(photo.AlbumID), validID(photo.ID)
	s.audit(ctx, audit)
	which := "одно из ваших фото"
	if caption := []rune(strings.TrimSpace(photo.Caption)); len(caption) > 0 {
		if len(caption) > 80 {
			caption = append(caption[:80], '…')
		}
		which = "фото «" + string(caption) + "»"
	}
	s.notifyOwner(ctx, photo.ShopID, "вуад: фото скрыто модератором",
		"по жалобе правообладателя "+which+" скрыто с витрины. В кабинете оно отмечено как заблокированное.")
	return nil
}

func (s *Service) UnblockPhoto(ctx context.Context, adminID, id uuid.UUID, req Action) error {
	audit, err := s.prepareAudit(ctx, adminID, "block_photo", req)
	if err != nil {
		return err
	}
	photo, err := s.Repository.UnblockPhoto(ctx, id)
	if errors.Is(err, application.ErrNotFound) {
		return missing("blocked photo not found")
	}
	if err != nil {
		return err
	}
	if err := s.Reprocess(ctx, photo.ID); err != nil {
		return fmt.Errorf("enqueue reprocess: %w", err)
	}
	audit.ShopID, audit.AlbumID, audit.PhotoID = validID(photo.ShopID), validID(photo.AlbumID), validID(photo.ID)
	audit.Note = "снятие блокировки: " + audit.Note
	s.audit(ctx, audit)
	s.revalidate(ctx, photo.ShopID)
	return nil
}

func (s *Service) SetAlbumBlocked(ctx context.Context, adminID, id uuid.UUID, req Action, blocked bool) error {
	audit, err := s.prepareAudit(ctx, adminID, "hide_album", req)
	if err != nil {
		return err
	}
	album, err := s.Repository.SetAlbumBlocked(ctx, id, blocked)
	if errors.Is(err, application.ErrNotFound) {
		return missing("album not found")
	}
	if err != nil {
		return err
	}
	audit.ShopID, audit.AlbumID = validID(album.ShopID), validID(album.ID)
	if !blocked {
		audit.Note = "снятие блокировки: " + audit.Note
	}
	s.audit(ctx, audit)
	if blocked {
		s.notifyOwner(ctx, album.ShopID, "вуад: альбом скрыт модератором",
			fmt.Sprintf("по жалобе правообладателя альбом «%s» скрыт с витрины.", album.Title))
	}
	s.revalidate(ctx, album.ShopID)
	return nil
}

func (s *Service) SetShopSuspended(ctx context.Context, adminID, id uuid.UUID, req Action, suspended bool) error {
	audit, err := s.prepareAudit(ctx, adminID, "suspend_shop", req)
	if err != nil {
		return err
	}
	shop, err := s.Repository.SetShopSuspended(ctx, id, suspended)
	if errors.Is(err, application.ErrNotFound) {
		if suspended {
			return missing("shop not found")
		}
		return missing("suspended shop not found")
	}
	if err != nil {
		return err
	}
	audit.ShopID = validID(shop.ID)
	if !suspended {
		audit.Note = "снятие блокировки: " + audit.Note
	}
	s.audit(ctx, audit)
	if suspended {
		s.notifyOwner(ctx, shop.ID, "вуад: магазин заблокирован модератором",
			"по жалобе правообладателя витрина снята с публикации. "+
				"Свяжитесь с поддержкой для выяснения обстоятельств.")
	} else {
		s.notifyOwner(ctx, shop.ID, "вуад: магазин снова опубликован",
			"блокировка снята, витрина снова доступна покупателям.")
		s.Notifier.Shop(shop.Slug)
	}
	return nil
}

func (s *Service) UnflagPhoto(ctx context.Context, adminID, id uuid.UUID) error {
	photo, err := s.Repository.GetPhoto(ctx, id)
	if errors.Is(err, application.ErrNotFound) {
		return missing("photo not found")
	}
	if err != nil {
		return fmt.Errorf("load photo: %w", err)
	}
	if err := s.Repository.UnflagPhoto(ctx, photo.ID); err != nil {
		return err
	}
	s.audit(ctx, Audit{AdminID: adminID, Action: "unflag_photo", ShopID: validID(photo.ShopID), PhotoID: validID(photo.ID)})
	return nil
}

func (s *Service) audit(ctx context.Context, entry Audit) {
	if err := s.Repository.Audit(ctx, entry); err != nil {
		s.Log.Error("write moderation log failed", "action", entry.Action, "error", err)
	}
}

func (s *Service) revalidate(ctx context.Context, shopID uuid.UUID) {
	shop, err := s.Repository.GetShop(ctx, shopID)
	if err != nil {
		s.Log.Warn("revalidate: load shop failed", "shop_id", shopID, "error", err)
		return
	}
	s.Notifier.Shop(shop.Slug)
}

func (s *Service) notifyOwner(ctx context.Context, shopID uuid.UUID, subject, what string) {
	shop, err := s.Repository.GetShop(ctx, shopID)
	if err != nil {
		s.Log.Error("notify owner: load shop failed", "shop_id", shopID, "error", err)
		return
	}
	s.Notifier.Shop(shop.Slug)
	email, err := s.Repository.GetOwnerEmail(ctx, shop.OwnerID)
	if err != nil {
		s.Log.Error("notify owner: load user failed", "error", err)
		return
	}
	if email == nil || *email == "" {
		return
	}
	text := fmt.Sprintf("Здравствуйте!\n\nВ вашем магазине «%s» (%s/%s) %s\n\n"+
		"Подробнее о правилах: %s/content-policy", shop.Name, s.SiteURL, shop.Slug, what, s.SiteURL)
	if err := s.Mail.Send(ctx, notification.Message{To: *email, Subject: subject, Text: text}); err != nil {
		s.Log.Error("enqueue email failed", "to", *email, "error", err)
	}
}

func (s *Service) ListFlaggedPhotos(ctx context.Context) ([]Photo, error) {
	return s.Repository.ListFlaggedPhotos(ctx)
}

func (s *Service) Overview(ctx context.Context) (Overview, error) {
	return s.Repository.Overview(ctx)
}

func (s *Service) ListShops(ctx context.Context, limit int32, search string) ([]ShopSummary, error) {
	return s.Repository.ListShops(ctx, limit, search)
}
