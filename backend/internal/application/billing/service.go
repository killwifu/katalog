// Package billing implements shop subscriptions, checkout, and payment settlement.
package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/payment"
)

var planIDs = []string{"free", "standard", "pro", "business"}

const (
	free     = "free"
	standard = "standard"
	month    = "month"
	year     = "year"
	active   = "active"
	canceled = "canceled"
	expired  = "expired"
)

type PlanInfo struct {
	ID                     string
	MaxPhotos, MaxStorage  int64
	PriceRub, PriceYearRub int64
}

type SubscriptionInfo struct {
	Plan, Status, Period string
	PeriodEnd            time.Time
	AutoRenew, CanResume bool
	NextPlan, NextPeriod *string
}

type FailedPaymentInfo struct {
	Plan, Period string
}

type Usage struct {
	Photos, StorageUsed, TrashPhotos, TrashBytes int64
}

type Summary struct {
	Plan, BillingState           string
	PaidUntil, TrialEndsAt       *time.Time
	TrialAvailable, AdminGranted bool
	Usage                        Usage
	Limits                       PlanInfo
	Subscription                 *SubscriptionInfo
	Plans                        []PlanInfo
	FailedPayment                *FailedPaymentInfo
}

func planInfo(options Options, id string) PlanInfo {
	limits := options.Limits(id)
	return PlanInfo{
		ID: id, MaxPhotos: limits.MaxPhotos, MaxStorage: limits.MaxStorage,
		PriceRub: options.Price(id, false) / 100, PriceYearRub: options.Price(id, true) / 100,
	}
}

func loadSubscription(ctx context.Context, repo quoteRepository, shopID uuid.UUID) (*Subscription, error) {
	sub, err := repo.GetSubscription(ctx, shopID)
	if errors.Is(err, application.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

func (s *Service) Get(ctx context.Context, shop Shop, options Options) (Summary, error) {
	photos, err := s.Repository.CountShopPhotos(ctx, shop.ID)
	if err != nil {
		return Summary{}, fmt.Errorf("count shop photos: %w", err)
	}
	trashPhotos, trashBytes, err := s.Repository.TrashUsage(ctx, shop.ID)
	if err != nil {
		return Summary{}, fmt.Errorf("trash usage: %w", err)
	}
	sub, err := loadSubscription(ctx, s.Repository, shop.ID)
	if err != nil {
		return Summary{}, fmt.Errorf("load subscription: %w", err)
	}

	resp := Summary{
		Plan: shop.Plan, BillingState: shop.BillingState, Limits: planInfo(options, shop.Plan),
		PaidUntil: shop.PaidUntil, TrialEndsAt: shop.TrialEndsAt, AdminGranted: shop.AdminGranted,
		Usage: Usage{Photos: photos, StorageUsed: shop.StorageUsed, TrashPhotos: trashPhotos, TrashBytes: trashBytes},
		Plans: make([]PlanInfo, 0, len(planIDs)),
	}
	// Пробный тариф доступен до оплаты витрины и до первой активации на аккаунте.
	if shop.Plan == free && shop.TrialEndsAt == nil && sub == nil {
		used, err := s.Repository.HasUsedTrial(ctx, shop.OwnerID)
		if err != nil {
			return Summary{}, fmt.Errorf("load account trial usage: %w", err)
		}
		resp.TrialAvailable = !used
	}
	for _, id := range planIDs {
		resp.Plans = append(resp.Plans, planInfo(options, id))
	}
	if sub != nil {
		info := &SubscriptionInfo{
			Plan: sub.Plan, Status: sub.Status, Period: sub.Period, PeriodEnd: sub.PeriodEnd,
			AutoRenew: sub.Status == active && sub.PaymentMethodID != nil && !sub.AutoRenewDisabled,
			CanResume: sub.Status == canceled && sub.PaymentMethodID != nil && sub.PeriodEnd.After(time.Now()),
			NextPlan:  sub.NextPlan,
		}
		if sub.NextPlan != nil {
			info.NextPeriod = &sub.NextPeriod
		}
		resp.Subscription = info
	}

	last, err := s.Repository.LastManualPayment(ctx, shop.ID)
	if err != nil && !errors.Is(err, application.ErrNotFound) {
		return Summary{}, fmt.Errorf("last payment: %w", err)
	}
	if err == nil && last.Status == payment.StatusCanceled && time.Since(last.CreatedAt) < 24*time.Hour {
		resp.FailedPayment = &FailedPaymentInfo{Plan: last.Plan, Period: last.Period}
	}
	return resp, nil
}

func (s *Service) ListPayments(ctx context.Context, shopID uuid.UUID) ([]Payment, error) {
	return s.Repository.ListPayments(ctx, shopID)
}

func (s *Service) StartTrial(ctx context.Context, shopID, ownerID uuid.UUID) error {
	tx, err := s.Repository.Begin(ctx)
	if err != nil {
		return fmt.Errorf("start trial transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.LockShopBilling(ctx, shopID); err != nil {
		return fmt.Errorf("lock trial: %w", err)
	}
	_, err = pendingCheckout(ctx, tx, shopID)
	if err == nil {
		return &application.Problem{Kind: application.Conflict, Code: "payment_pending", Message: "complete the pending payment before starting the trial"}
	}
	if !errors.Is(err, application.ErrNotFound) {
		return fmt.Errorf("check checkout before trial: %w", err)
	}
	n, err := tx.ClaimAccountTrial(ctx, ownerID)
	if err == nil && n > 0 {
		n, err = tx.StartTrial(ctx, shopID)
	}
	if err != nil {
		return fmt.Errorf("start trial: %w", err)
	}
	if n == 0 {
		return &application.Problem{Kind: application.Conflict, Code: "trial_unavailable", Message: "trial is available once per account and only on the free plan"}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit trial: %w", err)
	}
	return nil
}

func (s *Service) Resume(ctx context.Context, shopID uuid.UUID) error {
	n, err := s.Repository.ResumeSubscription(ctx, shopID)
	if err != nil {
		return err
	}
	if n == 0 {
		return &application.Problem{Kind: application.Conflict, Code: "resume_unavailable", Message: "auto-renewal can be resumed only for an unexpired subscription with a saved payment method"}
	}
	return nil
}

// Cancel отключает автопродление, сохраняя оплаченный период.
func (s *Service) Cancel(ctx context.Context, shopID uuid.UUID) error {
	tx, err := s.Repository.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin cancellation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.LockShopBilling(ctx, shopID); err != nil {
		return fmt.Errorf("lock billing: %w", err)
	}
	if _, err := tx.CancelSubscription(ctx, shopID); err != nil {
		return err
	}
	if err := tx.CancelUndispatchedRenewals(ctx, shopID); err != nil {
		return fmt.Errorf("cancel undispatched renewals: %w", err)
	}
	return tx.Commit(ctx)
}
