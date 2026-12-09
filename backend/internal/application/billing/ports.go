package billing

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/notification"
	"katalog/backend/internal/payment"
)

type Service struct {
	Repository Repository
	Gateway    payment.Gateway
	Mail       notification.Sender
	Log        *slog.Logger
}

type Options struct {
	Limits                   func(plan string) Limits
	Price                    func(plan string, year bool) int64
	Days                     func(year bool) int
	FirstStandardMonthShopID string
	ReceiptVATCode           int
	ReturnURL                string
	SiteURL                  string
}

type Limits struct {
	MaxPhotos  int64
	MaxStorage int64
}

type Shop struct {
	ID, OwnerID  uuid.UUID
	Plan, Status string
	BillingState string
	Name, Slug   string
	StorageUsed  int64
	PaidUntil    *time.Time
	TrialEndsAt  *time.Time
	AdminGranted bool
}

type Subscription struct {
	Plan, Status, Period   string
	PeriodStart, PeriodEnd time.Time
	PaymentMethodID        *string
	NextPlan               *string
	NextPeriod             string
	AutoRenewDisabled      bool
}

type Payment struct {
	ID, ShopID       uuid.UUID
	Plan             string
	FromPlan         *string
	Period, Kind     string
	Amount           int64
	Currency, Status string
	Recurring        bool
	ProviderID       *string
	CreatedAt        time.Time
	PeriodStart      *time.Time
	PeriodEnd        *time.Time
	CheckoutRequest  []byte
}

type Customer struct {
	Email         *string
	EmailVerified bool
}

type PaidSubscription struct {
	ShopID                 uuid.UUID
	Plan, Period           string
	PeriodStart, PeriodEnd time.Time
	PaymentMethodID        *string
	Recurring              bool
}

type quoteRepository interface {
	GetSubscription(context.Context, uuid.UUID) (Subscription, error)
	HasDiscountedFirstMonth(ctx context.Context, shopID uuid.UUID, start, end time.Time, amount int64) (bool, error)
}

type Repository interface {
	quoteRepository
	CountShopPhotos(context.Context, uuid.UUID) (int64, error)
	TrashUsage(context.Context, uuid.UUID) (photos, bytes int64, err error)
	HasUsedTrial(context.Context, uuid.UUID) (bool, error)
	LastManualPayment(context.Context, uuid.UUID) (Payment, error)
	ListPayments(context.Context, uuid.UUID) ([]Payment, error)
	ResumeSubscription(context.Context, uuid.UUID) (int64, error)
	ScheduleChange(ctx context.Context, shopID uuid.UUID, plan, period string) error
	GetCustomer(context.Context, uuid.UUID) (Customer, error)
	GetPayment(context.Context, uuid.UUID) (Payment, error)
	GetPaymentByProvider(context.Context, string) (Payment, error)
	CancelUnboundPayment(context.Context, uuid.UUID) (int64, error)
	BindManualPayment(ctx context.Context, id uuid.UUID, providerID string) (int64, error)
	BindRecurringPayment(ctx context.Context, attempt Payment, providerID string, succeeded bool) (int64, error)
	SettlePayment(ctx context.Context, providerID, status string) (Payment, error)
	Begin(context.Context) (Transaction, error)
}

type DeletionStore interface {
	LockShopBilling(context.Context, uuid.UUID) error
	CancelUndispatchedRenewals(context.Context, uuid.UUID) error
	PendingCheckout(ctx context.Context, shopID uuid.UUID, cutoff time.Time) (Payment, error)
}

type Transaction interface {
	quoteRepository
	DeletionStore
	Commit(context.Context) error
	Rollback(context.Context) error
	GetShop(context.Context, uuid.UUID) (Shop, error)
	GetCustomer(context.Context, uuid.UUID) (Customer, error)
	CreateManualPayment(context.Context, Payment) (Payment, error)
	ClaimAccountTrial(context.Context, uuid.UUID) (int64, error)
	StartTrial(context.Context, uuid.UUID) (int64, error)
	CancelSubscription(context.Context, uuid.UUID) (int64, error)
	GetPaymentByProvider(context.Context, string) (Payment, error)
	SettlePayment(ctx context.Context, providerID, status string) (Payment, error)
	HasOverlappingPayments(ctx context.Context, attempt Payment, currentEnd time.Time) (bool, error)
	UpsertPaidSubscription(context.Context, PaidSubscription) (time.Time, error)
	SetShopPlanPeriod(ctx context.Context, shopID uuid.UUID, plan string, until time.Time, adminGranted bool) error
	SetPaymentPeriod(ctx context.Context, paymentID uuid.UUID, start, end time.Time) error
}
