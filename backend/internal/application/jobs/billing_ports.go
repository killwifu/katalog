package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type BillingRepository interface {
	ExpirePaidShops(context.Context) ([]ExpiredShop, error)
	ExpireSubscriptions(context.Context) error
	GetOwnerEmail(context.Context, uuid.UUID) (*string, error)
	ShopsNearStorageLimit(context.Context, int64) ([]StorageWarning, error)
	ListSubscriptionsToRenew(context.Context, time.Time) ([]RenewingSubscription, error)
	ReserveRenewal(ctx context.Context, shopID uuid.UUID, cutoff time.Time, prepare func(RenewingSubscription) (RenewalAttempt, error)) (RenewalAttempt, RenewingSubscription, error)
	WithRenewalLock(ctx context.Context, shopID uuid.UUID, run func(RenewalDispatch) error) error
	ListStuckPayments(ctx context.Context, minAgeMinutes int32, retryAfter, orphanBefore time.Time) ([]StuckPayment, error)
	MarkPaymentReconcileChecked(context.Context, uuid.UUID) error
	CancelUnboundPayment(context.Context, uuid.UUID) (int64, error)
}

type RenewalDispatch interface {
	GetRenewalAttempt(context.Context, uuid.UUID) (RenewalAttempt, error)
	CheckRenewalAuthorization(ctx context.Context, shopID uuid.UUID, createdAt, cutoff time.Time) (bool, error)
	CancelUnboundPayment(context.Context, uuid.UUID) (int64, error)
	MarkRenewalDispatched(context.Context, uuid.UUID) (int64, error)
	BindRemotePayment(context.Context, uuid.UUID, string) error
}

type ExpiredShop struct {
	ID      uuid.UUID
	Slug    string
	Name    string
	OwnerID uuid.UUID
}

type StorageWarning struct {
	ID          uuid.UUID
	Name        string
	Slug        string
	StorageUsed int64
	Email       *string
}

type RenewingSubscription struct {
	ShopID          uuid.UUID
	Plan            string
	Period          string
	NextPlan        *string
	NextPeriod      string
	PeriodEnd       time.Time
	PaymentMethodID string
}

type RenewalAttempt struct {
	ID                uuid.UUID
	ShopID            uuid.UUID
	Plan              string
	Period            string
	Amount            int64
	Currency          string
	Status            string
	ProviderPaymentID *string
	CreatedAt         time.Time
	CheckoutRequest   []byte
	RenewalDispatched bool
}

type StuckPayment struct {
	ID                uuid.UUID
	ShopID            uuid.UUID
	ProviderPaymentID *string
	CreatedAt         time.Time
	Recurring         bool
	CheckoutRequest   []byte
}
