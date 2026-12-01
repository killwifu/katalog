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

// CheckShopDeletion runs inside the caller's deletion transaction. The same lock
// protects checkout and renewal so the cascade cannot delete an in-flight payment.
func CheckShopDeletion(ctx context.Context, store DeletionStore, shopID uuid.UUID) error {
	if err := store.LockShopBilling(ctx, shopID); err != nil {
		return fmt.Errorf("lock billing before deletion: %w", err)
	}
	if err := store.CancelUndispatchedRenewals(ctx, shopID); err != nil {
		return fmt.Errorf("cancel undispatched renewals before deletion: %w", err)
	}
	_, err := pendingCheckout(ctx, store, shopID)
	switch {
	case errors.Is(err, application.ErrNotFound):
		return nil
	case err == nil:
		return &application.Problem{Kind: application.Conflict, Code: "payment_pending", Message: "wait until the outstanding payment is complete"}
	default:
		return fmt.Errorf("check pending payment before deletion: %w", err)
	}
}

func pendingCheckout(ctx context.Context, store DeletionStore, shopID uuid.UUID) (Payment, error) {
	return store.PendingCheckout(ctx, shopID, time.Now().Add(-payment.ManualCheckoutAbandonAge))
}
