package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"katalog/backend/internal/application/billing"
	"katalog/backend/internal/db"
)

type Billing struct {
	billingQueries
	pool *pgxpool.Pool
}

func NewBilling(pool *pgxpool.Pool) *Billing {
	return &Billing{pool: pool, billingQueries: billingQueries{db.New(pool)}}
}

type billingQueries struct{ *db.Queries }

type billingTransaction struct {
	billingQueries
	tx pgx.Tx
}

func (s *Billing) Begin(ctx context.Context) (billing.Transaction, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return billingTransaction{billingQueries{s.WithTx(tx)}, tx}, nil
}

func (s billingTransaction) Commit(ctx context.Context) error { return s.tx.Commit(ctx) }

func (s billingTransaction) Rollback(ctx context.Context) error { return s.tx.Rollback(ctx) }

// CheckBillingBeforeDeletion uses the same transaction as the caller's cascade.
func CheckBillingBeforeDeletion(ctx context.Context, q *db.Queries, shopID uuid.UUID) error {
	return billing.CheckShopDeletion(ctx, billingQueries{q}, shopID)
}

func billingTime(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	return &value.Time
}

func (s billingQueries) GetShop(ctx context.Context, id uuid.UUID) (billing.Shop, error) {
	row, err := s.GetShopByID(ctx, id)
	return billing.Shop{
		ID: row.ID, OwnerID: row.OwnerID, Plan: string(row.Plan), Status: string(row.Status), BillingState: string(row.BillingState),
		Name: row.Name, Slug: row.Slug, StorageUsed: row.StorageUsed,
		PaidUntil: billingTime(row.PaidUntil), TrialEndsAt: billingTime(row.TrialEndsAt),
	}, repoError(err)
}

func (s billingQueries) GetSubscription(ctx context.Context, id uuid.UUID) (billing.Subscription, error) {
	row, err := s.GetSubscriptionByShop(ctx, id)
	var nextPlan *string
	if row.NextPlan.Valid {
		plan := string(row.NextPlan.ShopPlan)
		nextPlan = &plan
	}
	return billing.Subscription{
		Plan: string(row.Plan), Status: string(row.Status), Period: string(row.Period),
		PeriodStart: row.PeriodStart.Time, PeriodEnd: row.PeriodEnd.Time,
		PaymentMethodID: row.PaymentMethodID, AutoRenewDisabled: row.AutoRenewDisabled,
		NextPlan: nextPlan, NextPeriod: string(row.NextPeriod.BillingPeriod),
	}, repoError(err)
}

func (s billingQueries) GetCustomer(ctx context.Context, id uuid.UUID) (billing.Customer, error) {
	row, err := s.GetUserByID(ctx, id)
	return billing.Customer{Email: row.Email, EmailVerified: row.EmailVerifiedAt.Valid}, repoError(err)
}

func (s billingQueries) TrashUsage(ctx context.Context, shopID uuid.UUID) (int64, int64, error) {
	row, err := s.Queries.TrashUsage(ctx, shopID)
	return row.Photos, row.Bytes, err
}

func (s billingQueries) HasDiscountedFirstMonth(ctx context.Context, shopID uuid.UUID, start, end time.Time, amount int64) (bool, error) {
	return s.HasFirstStandardMonthPayment(ctx, db.HasFirstStandardMonthPaymentParams{
		ShopID: shopID, PeriodStart: timestamp(start), PeriodEnd: timestamp(end), Amount: amount,
	})
}

func (s billingQueries) ScheduleChange(ctx context.Context, shopID uuid.UUID, plan, period string) error {
	_, err := s.ScheduleSubscriptionChange(ctx, db.ScheduleSubscriptionChangeParams{
		ShopID: shopID, NextPlan: db.ShopPlan(plan), NextPeriod: db.BillingPeriod(period),
	})
	return err
}

func billingPayment(row db.Payment) billing.Payment {
	var from *string
	if row.FromPlan.Valid {
		plan := string(row.FromPlan.ShopPlan)
		from = &plan
	}
	return billing.Payment{
		ID: row.ID, ShopID: row.ShopID, Plan: string(row.Plan), FromPlan: from, Period: string(row.Period), Kind: row.Kind,
		Amount: row.Amount, Currency: row.Currency, Status: string(row.Status), Recurring: row.Recurring,
		ProviderID: row.ProviderPaymentID, CreatedAt: row.CreatedAt.Time,
		PeriodStart: billingTime(row.PeriodStart), PeriodEnd: billingTime(row.PeriodEnd), CheckoutRequest: row.CheckoutRequest,
	}
}

func (s billingQueries) LastManualPayment(ctx context.Context, shopID uuid.UUID) (billing.Payment, error) {
	row, err := s.Queries.LastManualPayment(ctx, shopID)
	return billingPayment(row), repoError(err)
}

func (s billingQueries) ListPayments(ctx context.Context, shopID uuid.UUID) ([]billing.Payment, error) {
	rows, err := s.Queries.ListPayments(ctx, shopID)
	return projectRows(rows, err, billingPayment)
}

func (s billingQueries) GetPayment(ctx context.Context, id uuid.UUID) (billing.Payment, error) {
	row, err := s.GetPaymentByID(ctx, id)
	return billingPayment(row), repoError(err)
}

func (s billingQueries) GetPaymentByProvider(ctx context.Context, id string) (billing.Payment, error) {
	row, err := s.GetPaymentByProviderID(ctx, &id)
	return billingPayment(row), repoError(err)
}

func (s billingQueries) PendingCheckout(ctx context.Context, shopID uuid.UUID, cutoff time.Time) (billing.Payment, error) {
	row, err := s.GetPendingCheckout(ctx, db.GetPendingCheckoutParams{ShopID: shopID, UnboundCutoff: timestamp(cutoff)})
	return billingPayment(row), repoError(err)
}

func (s billingQueries) CreateManualPayment(ctx context.Context, attempt billing.Payment) (billing.Payment, error) {
	params := db.CreateManualPaymentParams{
		ID: attempt.ID, ShopID: attempt.ShopID, Plan: db.ShopPlan(attempt.Plan), Amount: attempt.Amount, Period: db.BillingPeriod(attempt.Period),
		Kind: attempt.Kind, CheckoutRequest: attempt.CheckoutRequest,
	}
	if attempt.FromPlan != nil {
		params.FromPlan = db.NullShopPlan{ShopPlan: db.ShopPlan(*attempt.FromPlan), Valid: true}
	}
	if attempt.PeriodEnd != nil {
		params.PeriodEnd = timestamp(*attempt.PeriodEnd)
	}
	row, err := s.Queries.CreateManualPayment(ctx, params)
	return billingPayment(row), repoError(err)
}

func (s billingQueries) BindManualPayment(ctx context.Context, id uuid.UUID, providerID string) (int64, error) {
	return s.BindManualPaymentProvider(ctx, db.BindManualPaymentProviderParams{ID: id, ProviderPaymentID: &providerID})
}

func (s billingQueries) BindRecurringPayment(ctx context.Context, attempt billing.Payment, providerID string, succeeded bool) (int64, error) {
	return s.BindVerifiedRecurringPayment(ctx, db.BindVerifiedRecurringPaymentParams{
		ID: attempt.ID, ShopID: attempt.ShopID, Amount: attempt.Amount, Currency: attempt.Currency,
		ProviderPaymentID: &providerID, Succeeded: succeeded,
	})
}

func (s billingQueries) SettlePayment(ctx context.Context, id, status string) (billing.Payment, error) {
	row, err := s.Queries.SettlePayment(ctx, db.SettlePaymentParams{ProviderPaymentID: &id, Status: db.PaymentStatus(status)})
	return billingPayment(row), repoError(err)
}

func (s billingQueries) HasOverlappingPayments(ctx context.Context, attempt billing.Payment, currentEnd time.Time) (bool, error) {
	return s.HasOverlappingMonthlyOrAnnualPayment(ctx, db.HasOverlappingMonthlyOrAnnualPaymentParams{
		ShopID: attempt.ShopID, CurrentPeriodEnd: timestamp(currentEnd), CheckoutCreatedAt: timestamp(attempt.CreatedAt), Recurring: attempt.Recurring,
	})
}

func (s billingQueries) UpsertPaidSubscription(ctx context.Context, sub billing.PaidSubscription) (time.Time, error) {
	row, err := s.UpsertSubscriptionPaid(ctx, db.UpsertSubscriptionPaidParams{
		ShopID: sub.ShopID, Plan: db.ShopPlan(sub.Plan), Period: db.BillingPeriod(sub.Period),
		PeriodStart: timestamp(sub.PeriodStart), PeriodEnd: timestamp(sub.PeriodEnd),
		PaymentMethodID: sub.PaymentMethodID, Recurring: sub.Recurring,
	})
	return row.PeriodEnd.Time, repoError(err)
}

func (s billingQueries) SetShopPlanPeriod(ctx context.Context, id uuid.UUID, plan string, until time.Time, adminGranted bool) error {
	return s.Queries.SetShopPlanPeriod(ctx, db.SetShopPlanPeriodParams{ID: id, Plan: db.ShopPlan(plan), PaidUntil: timestamp(until), AdminGranted: adminGranted})
}

func (s billingQueries) SetPaymentPeriod(ctx context.Context, id uuid.UUID, start, end time.Time) error {
	return s.Queries.SetPaymentPeriod(ctx, db.SetPaymentPeriodParams{ID: id, PeriodStart: timestamp(start), PeriodEnd: timestamp(end)})
}
