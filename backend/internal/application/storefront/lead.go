package storefront

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

type LeadInput struct {
	ShopKey   string
	PhotoKey  string
	Channel   string
	VisitorID string
	ClientIP  string
}

// RecordLead returns a visitor ID to set when a request reached the recording
// step without an existing ID, including when the write itself fails.
func (s *Service) RecordLead(ctx context.Context, in LeadInput) (string, error) {
	switch in.Channel {
	case "telegram", "whatsapp", "max", "vk", "avito":
	default:
		return "", invalid("invalid_channel", "channel must be one of: telegram, whatsapp, max, vk, avito")
	}
	shopID, err := uuid.Parse(in.ShopKey)
	if err != nil {
		return "", notFound("shop")
	}
	activeID, err := s.Repository.ActiveShopID(ctx, shopID)
	if errors.Is(err, application.ErrNotFound) {
		return "", notFound("shop")
	}
	if err != nil {
		return "", fmt.Errorf("load shop for lead: %w", err)
	}

	var photoID uuid.NullUUID
	if in.PhotoKey != "" {
		pid, err := uuid.Parse(in.PhotoKey)
		if err != nil {
			return "", invalid("invalid_photo_id", "invalid photo_id")
		}
		// Record the lead even when the photo could not be matched to the shop.
		if confirmed, err := s.Repository.ShopPhotoID(ctx, activeID, pid); err == nil {
			photoID = uuid.NullUUID{UUID: confirmed, Valid: true}
		}
	}

	var newVisitorID string
	if in.VisitorID == "" {
		buf := make([]byte, 16)
		_, _ = rand.Read(buf)
		newVisitorID = hex.EncodeToString(buf)
		in.VisitorID = newVisitorID
	}
	sum := sha256.Sum256([]byte(in.VisitorID + "|" + in.ClientIP))
	if err := s.Repository.RecordLead(ctx, Lead{
		ShopID: activeID, PhotoID: photoID, Channel: in.Channel, VisitorHash: hex.EncodeToString(sum[:16]),
	}); err != nil {
		return newVisitorID, fmt.Errorf("create lead click: %w", err)
	}
	return newVisitorID, nil
}
