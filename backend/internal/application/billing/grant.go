package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

func (s *Service) Grant(ctx context.Context, shopID uuid.UUID, plan string, days int) (time.Time, error) {
	if planRank(plan) <= 0 {
		return time.Time{}, &application.Problem{Kind: application.Invalid, Code: "invalid_grant_plan", Message: "choose a paid plan"}
	}
	if days < 1 || days > 365 {
		return time.Time{}, &application.Problem{Kind: application.Invalid, Code: "invalid_grant_duration", Message: "duration_days must be between 1 and 365"}
	}

	tx, err := s.Repository.Begin(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("begin subscription grant: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.LockShopBilling(ctx, shopID); err != nil {
		return time.Time{}, fmt.Errorf("lock billing for subscription grant: %w", err)
	}
	shop, err := tx.GetShop(ctx, shopID)
	if errors.Is(err, application.ErrNotFound) || (err == nil && shop.Status == "deleted") {
		return time.Time{}, &application.Problem{Kind: application.NotFound, Code: "not_found", Message: "shop not found"}
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("load shop for subscription grant: %w", err)
	}
	if shop.Status != "active" {
		return time.Time{}, &application.Problem{Kind: application.Conflict, Code: "grant_shop_inactive", Message: "shop must be active"}
	}
	sub, err := loadSubscription(ctx, tx, shopID)
	if err != nil {
		return time.Time{}, fmt.Errorf("load subscription for grant: %w", err)
	}
	now := time.Now().UTC()
	if (shop.TrialEndsAt != nil && shop.TrialEndsAt.After(now)) ||
		(shop.Plan != free && (shop.PaidUntil == nil || shop.PaidUntil.After(now))) ||
		(sub != nil && sub.Status != expired && sub.PeriodEnd.After(now)) {
		return time.Time{}, &application.Problem{Kind: application.Conflict, Code: "grant_period_active", Message: "shop already has an active plan period"}
	}
	if _, err := pendingCheckout(ctx, tx, shopID); err == nil {
		return time.Time{}, &application.Problem{Kind: application.Conflict, Code: "grant_payment_pending", Message: "wait until the outstanding payment is complete"}
	} else if !errors.Is(err, application.ErrNotFound) {
		return time.Time{}, fmt.Errorf("check pending payment for grant: %w", err)
	}

	until := now.AddDate(0, 0, days)
	if err := tx.SetShopPlanPeriod(ctx, shopID, plan, until, true); err != nil {
		return time.Time{}, fmt.Errorf("set granted plan: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return time.Time{}, fmt.Errorf("commit subscription grant: %w", err)
	}
	return until, nil
}
