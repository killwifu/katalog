package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/application/jobs"
	"katalog/backend/internal/db"
)

func (s *Jobs) ExpirePaidShops(ctx context.Context) ([]jobs.ExpiredShop, error) {
	rows, err := s.Queries.ExpirePaidShops(ctx)
	return projectRows(rows, err, func(row db.ExpirePaidShopsRow) jobs.ExpiredShop { return jobs.ExpiredShop(row) })
}

func (s *Jobs) GetOwnerEmail(ctx context.Context, id uuid.UUID) (*string, error) {
	user, err := s.GetUserByID(ctx, id)
	return user.Email, repoError(err)
}

func (s *Jobs) ShopsNearStorageLimit(ctx context.Context, maxBytes int64) ([]jobs.StorageWarning, error) {
	rows, err := s.Queries.ShopsNearStorageLimit(ctx, maxBytes)
	return projectRows(rows, err, func(row db.ShopsNearStorageLimitRow) jobs.StorageWarning { return jobs.StorageWarning(row) })
}

func projectSubscription(row db.Subscription) jobs.RenewingSubscription {
	sub := jobs.RenewingSubscription{
		ShopID: row.ShopID, Plan: string(row.Plan), Period: string(row.Period),
		NextPeriod: string(row.NextPeriod.BillingPeriod), PeriodEnd: row.PeriodEnd.Time,
	}
	if row.NextPlan.Valid {
		value := string(row.NextPlan.ShopPlan)
		sub.NextPlan = &value
	}
	if row.PaymentMethodID != nil {
		sub.PaymentMethodID = *row.PaymentMethodID
	}
	return sub
}

func (s *Jobs) ListSubscriptionsToRenew(ctx context.Context, cutoff time.Time) ([]jobs.RenewingSubscription, error) {
	rows, err := s.Queries.ListSubscriptionsToRenew(ctx, db.ListSubscriptionsToRenewParams{UnboundCutoff: timestamp(cutoff)})
	return projectRows(rows, err, projectSubscription)
}

func projectRenewal(row db.Payment) jobs.RenewalAttempt {
	return jobs.RenewalAttempt{
		ID: row.ID, ShopID: row.ShopID, Plan: string(row.Plan), Period: string(row.Period),
		Amount: row.Amount, Currency: row.Currency, Status: string(row.Status),
		ProviderPaymentID: row.ProviderPaymentID, CreatedAt: row.CreatedAt.Time,
		CheckoutRequest: row.CheckoutRequest, RenewalDispatched: row.RenewalDispatched,
	}
}

// ReserveRenewal verifies eligibility under the shop lock and commits the
// exact payment request before any call can be sent to the provider.
func (s *Jobs) ReserveRenewal(ctx context.Context, shopID uuid.UUID, cutoff time.Time, prepare func(jobs.RenewingSubscription) (jobs.RenewalAttempt, error)) (jobs.RenewalAttempt, jobs.RenewingSubscription, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return jobs.RenewalAttempt{}, jobs.RenewingSubscription{}, fmt.Errorf("begin renewal transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.WithTx(tx)
	if err := q.LockShopBilling(ctx, shopID); err != nil {
		return jobs.RenewalAttempt{}, jobs.RenewingSubscription{}, fmt.Errorf("lock renewal: %w", err)
	}
	subs, err := q.ListSubscriptionsToRenew(ctx, db.ListSubscriptionsToRenewParams{
		ShopID: uuid.NullUUID{UUID: shopID, Valid: true}, UnboundCutoff: timestamp(cutoff),
	})
	if err != nil {
		return jobs.RenewalAttempt{}, jobs.RenewingSubscription{}, fmt.Errorf("recheck due subscription: %w", err)
	}
	if len(subs) == 0 {
		return jobs.RenewalAttempt{}, jobs.RenewingSubscription{}, jobs.ErrNotFound
	}
	sub := projectSubscription(subs[0])
	attempt, err := prepare(sub)
	if err != nil {
		return jobs.RenewalAttempt{}, jobs.RenewingSubscription{}, err
	}
	row, err := q.CreatePayment(ctx, db.CreatePaymentParams{
		ID: uuid.NullUUID{UUID: attempt.ID, Valid: true}, ShopID: shopID,
		Plan: db.ShopPlan(attempt.Plan), Period: db.BillingPeriod(attempt.Period),
		Amount: attempt.Amount, Currency: attempt.Currency, Recurring: true, Kind: "period",
		CheckoutRequest: attempt.CheckoutRequest,
	})
	if err != nil {
		return jobs.RenewalAttempt{}, jobs.RenewingSubscription{}, fmt.Errorf("create recurring payment: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return jobs.RenewalAttempt{}, jobs.RenewingSubscription{}, fmt.Errorf("commit recurring payment: %w", err)
	}
	return projectRenewal(row), sub, nil
}

func (s *Jobs) WithRenewalLock(ctx context.Context, shopID uuid.UUID, run func(jobs.RenewalDispatch) error) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire renewal connection: %w", err)
	}
	q := db.New(conn)
	locked := false
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if locked && q.UnlockShopBillingSession(cleanup, shopID) == nil {
			conn.Release()
		} else {
			// A connection possibly holding a lock must stay out of the pool.
			_ = conn.Hijack().Close(cleanup)
		}
	}()
	if err := q.LockShopBillingSession(ctx, shopID); err != nil {
		return fmt.Errorf("lock billing: %w", err)
	}
	locked = true
	return run(renewalDispatch{q})
}

type renewalDispatch struct{ *db.Queries }

func (s renewalDispatch) GetRenewalAttempt(ctx context.Context, id uuid.UUID) (jobs.RenewalAttempt, error) {
	row, err := s.GetPaymentByID(ctx, id)
	return projectRenewal(row), repoError(err)
}

func (s renewalDispatch) CheckRenewalAuthorization(ctx context.Context, shopID uuid.UUID, createdAt, cutoff time.Time) (bool, error) {
	result, err := s.Queries.CheckRenewalAuthorization(ctx, db.CheckRenewalAuthorizationParams{
		ShopID: shopID, RenewalCreatedAt: timestamp(createdAt), UnboundCutoff: timestamp(cutoff),
	})
	return result.Bool, err
}

func (s renewalDispatch) BindRemotePayment(ctx context.Context, id uuid.UUID, remoteID string) error {
	return s.SetPaymentProvider(ctx, db.SetPaymentProviderParams{ID: id, ProviderPaymentID: &remoteID})
}

func (s *Jobs) ListStuckPayments(ctx context.Context, minAgeMinutes int32, retryAfter, orphanBefore time.Time) ([]jobs.StuckPayment, error) {
	rows, err := s.Queries.ListStuckPayments(ctx, db.ListStuckPaymentsParams{
		OlderThanMinutes: minAgeMinutes, RecurringRetryAfter: timestamp(retryAfter), ManualOrphanBefore: timestamp(orphanBefore),
	})
	return projectRows(rows, err, func(row db.ListStuckPaymentsRow) jobs.StuckPayment {
		return jobs.StuckPayment{
			ID: row.ID, ShopID: row.ShopID, ProviderPaymentID: row.ProviderPaymentID,
			CreatedAt: row.CreatedAt.Time, Recurring: row.Recurring, CheckoutRequest: row.CheckoutRequest,
		}
	})
}
