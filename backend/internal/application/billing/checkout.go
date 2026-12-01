package billing

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/notification"
	"katalog/backend/internal/payment"
)

type Checkout struct {
	PaymentID, ConfirmationURL string
	Scheduled                  bool
}

func (s *Service) Subscribe(ctx context.Context, shop Shop, choice PlanChoice, options Options) (Checkout, error) {
	sub, quote, err := s.quoteSelection(ctx, shop, choice, options)
	if err != nil {
		return Checkout{}, err
	}

	switch quote.Action {
	case "trial_active":
		return Checkout{}, trialActive()
	case "current":
		return Checkout{}, &application.Problem{Kind: application.Conflict, Code: "plan_is_current", Message: "this plan is already active"}
	case "schedule":
		switch {
		case sub != nil && choice.Plan == free:
			err = s.Cancel(ctx, shop.ID)
		case sub != nil && paidPeriodActive(shop, sub, time.Now()):
			err = s.Repository.ScheduleChange(ctx, shop.ID, choice.Plan, quote.Period)
		}
		if err != nil {
			return Checkout{}, fmt.Errorf("schedule plan change: %w", err)
		}
		return Checkout{Scheduled: true}, nil
	}

	if !s.Gateway.Enabled() || options.ReceiptVATCode < 1 || options.ReceiptVATCode > 12 {
		return Checkout{}, &application.Problem{Kind: application.Unavailable, Code: "billing_unavailable", Message: "payments or receipt VAT are not configured"}
	}
	return s.checkout(ctx, shop.ID, quote.Plan, quote.Period, options)
}

// reserveManualCheckout сериализует выбор незавершённой оплаты магазина.
// Запись с idempotence key и точным телом запроса существует до вызова ЮKassa.
func (s *Service) reserveManualCheckout(ctx context.Context, shopID uuid.UUID, desiredPlan string, annual bool, options Options) (Payment, error) {
	tx, err := s.Repository.Begin(ctx)
	if err != nil {
		return Payment{}, fmt.Errorf("begin checkout transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.LockShopBilling(ctx, shopID); err != nil {
		return Payment{}, fmt.Errorf("lock checkout: %w", err)
	}
	pay, err := pendingCheckout(ctx, tx, shopID)
	if err == nil {
		return pay, nil
	}
	if !errors.Is(err, application.ErrNotFound) {
		return Payment{}, fmt.Errorf("find pending checkout: %w", err)
	}

	// Прошлый платёж мог завершиться, пока запрос ждал замка.
	shop, err := tx.GetShop(ctx, shopID)
	if err != nil {
		return Payment{}, fmt.Errorf("load current shop: %w", err)
	}
	sub, err := loadSubscription(ctx, tx, shopID)
	if err != nil {
		return Payment{}, fmt.Errorf("load current subscription: %w", err)
	}
	quote, err := quotePlan(ctx, tx, shop, sub, desiredPlan, annual, time.Now(), options)
	if err != nil {
		return Payment{}, fmt.Errorf("quote current plan: %w", err)
	}
	if quote.Action == "trial_active" {
		return Payment{}, trialActive()
	}
	if quote.Action != "pay" || (quote.Period == year) != annual {
		return Payment{}, &application.Problem{Kind: application.Conflict, Code: "plan_is_current", Message: "the selected plan no longer requires payment"}
	}

	owner, err := tx.GetCustomer(ctx, shop.OwnerID)
	if err != nil {
		return Payment{}, fmt.Errorf("load receipt customer: %w", err)
	}
	if owner.Email == nil || *owner.Email == "" || !owner.EmailVerified {
		return Payment{}, &application.Problem{Kind: application.Forbidden, Code: "email_not_verified", Message: "a verified email is required for the receipt"}
	}

	attempt := Payment{
		ID: uuid.New(), ShopID: shopID, Plan: quote.Plan, Amount: quote.AmountKopecks,
		Period: quote.Period, Kind: quote.Kind,
	}
	if quote.FromPlan != "" {
		attempt.FromPlan = &quote.FromPlan
	}
	if quote.Kind == "upgrade" {
		attempt.PeriodEnd = &quote.PeriodEnd
	}
	attempt.CheckoutRequest, err = s.manualCheckoutRequest(attempt, shop.Slug, *owner.Email, options)
	if err != nil {
		return Payment{}, err
	}
	pay, err = tx.CreateManualPayment(ctx, attempt)
	if err != nil {
		return Payment{}, fmt.Errorf("create checkout payment: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Payment{}, fmt.Errorf("commit checkout: %w", err)
	}
	return pay, nil
}

func (s *Service) manualCheckoutRequest(pay Payment, slug, email string, options Options) ([]byte, error) {
	returnURL, err := url.Parse(options.ReturnURL)
	if err != nil {
		return nil, fmt.Errorf("parse payment return URL: %w", err)
	}
	query := returnURL.Query()
	query.Set("payment", pay.ID.String())
	returnURL.RawQuery = query.Encode()
	plan := notification.PlanName(pay.Plan)
	period := "месяц"
	if pay.Period == year {
		period = "год"
	}
	itemName := fmt.Sprintf("Доступ к сервису ВУАД, тариф «%s» (%s)", plan, period)
	if pay.Kind == "upgrade" {
		itemName = fmt.Sprintf("Доплата за повышение тарифа ВУАД до «%s»", plan)
	}
	return s.Gateway.EncodePayment(payment.Request{
		Amount: pay.Amount, Currency: "RUB",
		ReceiptEmail: email, ReceiptDescription: itemName, ReceiptVATCode: options.ReceiptVATCode,
		ReturnURL:   returnURL.String(),
		Description: fmt.Sprintf("Тариф «%s» (%s) для %s", plan, period, slug),

		Metadata: map[string]string{
			"payment_id": pay.ID.String(),
			"shop_id":    pay.ShopID.String(),
			"period":     pay.Period,
		},
	})
}

func (s *Service) checkout(ctx context.Context, shopID uuid.UUID, plan, period string, options Options) (Checkout, error) {
	for range 2 {
		pay, err := s.reserveManualCheckout(ctx, shopID, plan, period == year, options)
		if err != nil {
			return Checkout{}, fmt.Errorf("reserve manual checkout: %w", err)
		}
		if pay.Recurring {
			break
		}

		sameSelection := pay.Plan == plan && pay.Period == period
		var remote payment.Payment
		if pay.ProviderID != nil {
			remote, err = s.Gateway.GetPayment(ctx, *pay.ProviderID)
		} else if sameSelection && len(pay.CheckoutRequest) > 0 && time.Since(pay.CreatedAt) < payment.PaymentRetryWindow {
			remote, err = s.Gateway.CreatePaymentJSON(ctx, pay.ID.String(), pay.CheckoutRequest)
			if errors.Is(err, payment.ErrRejected) {
				if _, cancelErr := s.Repository.CancelUnboundPayment(ctx, pay.ID); cancelErr != nil {
					s.Log.Error("cancel rejected checkout", "payment_id", pay.ID, "error", cancelErr)
				}
			}
			if err == nil && remote.ID == "" {
				err = errors.New("payment provider returned no payment id")
			}
			if err == nil {
				n, bindErr := s.Repository.BindManualPayment(ctx, pay.ID, remote.ID)
				if bindErr != nil {
					return Checkout{}, fmt.Errorf("save provider payment id: %w", bindErr)
				}
				if n == 0 {
					// Одновременный ретрай мог уже привязать платёж. Отменённая
					// непривязанная запись не должна отдавать ссылку оплаты.
					existing, lookupErr := s.Repository.GetPaymentByProvider(ctx, remote.ID)
					if lookupErr != nil || existing.ID != pay.ID {
						break
					}
				}
			}
		} else {
			break
		}
		if err != nil {
			s.Log.Error("manual checkout provider request failed", "payment_id", pay.ID, "error", err)
			return Checkout{}, &application.Problem{Kind: application.BadGateway, Code: "payment_provider_error", Message: "payment provider is unavailable, try again later"}
		}

		switch remote.Status {
		case payment.StatusCanceled:
			if err := s.settlePaymentCanceled(ctx, remote); err != nil {
				return Checkout{}, fmt.Errorf("cancel expired checkout: %w", err)
			}
			if pay.ProviderID == nil {
				return Checkout{}, &application.Problem{Kind: application.BadGateway, Code: "payment_provider_error", Message: "payment provider canceled the checkout"}
			}
			continue
		case payment.StatusSucceeded:
			if err := s.settlePaymentSucceeded(ctx, remote, options); err != nil {
				return Checkout{}, fmt.Errorf("settle completed checkout: %w", err)
			}
			if !sameSelection {
				continue
			}
			return Checkout{PaymentID: pay.ID.String()}, nil
		case payment.StatusPending:
			if sameSelection && remote.Confirmation != nil && remote.Confirmation.ConfirmationURL != "" {
				return Checkout{PaymentID: pay.ID.String(), ConfirmationURL: remote.Confirmation.ConfirmationURL}, nil
			}
		}
		break
	}
	return Checkout{}, &application.Problem{Kind: application.Conflict, Code: "payment_pending", Message: "complete the pending payment or wait for it to expire"}
}
