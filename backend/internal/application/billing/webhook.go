package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/notification"
	"katalog/backend/internal/payment"
)

func (s *Service) CheckWebhookAvailability() error {
	if !s.Gateway.Enabled() {
		return &application.Problem{Kind: application.Unavailable, Code: "billing_unavailable", Message: "payments are not configured"}
	}
	return nil
}

// ProcessWebhook сверяет статус с ЮKassa. Входящему событию доверяем только id.
func (s *Service) ProcessWebhook(ctx context.Context, providerID string, options Options) error {
	if providerID == "" {
		return &application.Problem{Kind: application.Invalid, Code: "invalid_notification", Message: "object.id is required"}
	}
	verified, err := s.Gateway.GetPayment(ctx, providerID)
	if err != nil {
		s.Log.Error("webhook: verify payment failed", "provider_payment_id", providerID, "error", err)
		return &application.Problem{Kind: application.BadGateway, Code: "payment_provider_error", Message: "cannot verify payment"}
	}

	err = s.settleVerifiedPayment(ctx, verified, options)
	if errors.Is(err, errUnknownPayment) {
		bound, bindErr := s.bindVerifiedRecurringPayment(ctx, verified)
		if bindErr != nil {
			return fmt.Errorf("bind verified recurring payment: %w", bindErr)
		}
		if bound {
			err = s.settleVerifiedPayment(ctx, verified, options)
		}
	}
	if errors.Is(err, errUnknownPayment) {
		// Платёж ещё не привязан у нас. Ответ заставит провайдера повторить доставку.
		return &application.Problem{Kind: application.NotFound, Code: "unknown_payment", Message: "payment is not registered yet"}
	}
	return err
}

func (s *Service) settleVerifiedPayment(ctx context.Context, remote payment.Payment, options Options) error {
	switch remote.Status {
	case payment.StatusSucceeded:
		return s.settlePaymentSucceeded(ctx, remote, options)
	case payment.StatusCanceled:
		return s.settlePaymentCanceled(ctx, remote)
	default:
		return nil
	}
}

// bindVerifiedRecurringPayment восстанавливает потерянный ответ на автосписание.
func (s *Service) bindVerifiedRecurringPayment(ctx context.Context, remote payment.Payment) (bool, error) {
	id, err := uuid.Parse(remote.Metadata["payment_id"])
	if err != nil {
		return false, nil
	}
	pay, err := s.Repository.GetPayment(ctx, id)
	if errors.Is(err, application.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !pay.Recurring || !remote.MatchesAttempt(pay.ID.String(), pay.ShopID.String(), pay.Amount, pay.Currency) {
		return false, nil
	}
	if pay.ProviderID != nil {
		return *pay.ProviderID == remote.ID, nil
	}
	n, err := s.Repository.BindRecurringPayment(ctx, pay, remote.ID, remote.Status == payment.StatusSucceeded)
	if err != nil || n > 0 {
		return n > 0, err
	}
	// Другой обработчик мог уже привязать тот же id.
	linked, err := s.Repository.GetPaymentByProvider(ctx, remote.ID)
	if errors.Is(err, application.ErrNotFound) {
		return false, nil
	}
	return linked.ID == id, err
}

var errUnknownPayment = errors.New("unknown provider payment")

// settlePaymentSucceeded переводит платёж из pending и активирует
// оплаченный период в одной транзакции. Повторный вызов не меняет подписку.
func (s *Service) settlePaymentSucceeded(ctx context.Context, remote payment.Payment, options Options) error {
	tx, err := s.Repository.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	registered, err := tx.GetPaymentByProvider(ctx, remote.ID)
	if errors.Is(err, application.ErrNotFound) {
		return errUnknownPayment
	}
	if err != nil {
		return fmt.Errorf("load payment: %w", err)
	}
	if err := tx.LockShopBilling(ctx, registered.ShopID); err != nil {
		return fmt.Errorf("lock billing: %w", err)
	}

	pay, err := tx.SettlePayment(ctx, remote.ID, payment.StatusSucceeded)
	if errors.Is(err, application.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("settle payment: %w", err)
	}

	var paymentMethodID *string
	if pay.Recurring && remote.PaymentMethod != nil && remote.PaymentMethod.Saved {
		paymentMethodID = &remote.PaymentMethod.ID
	}
	shop, err := tx.GetShop(ctx, pay.ShopID)
	if err != nil {
		return fmt.Errorf("load shop: %w", err)
	}
	sub, err := loadSubscription(ctx, tx, pay.ShopID)
	if err != nil {
		return fmt.Errorf("load subscription: %w", err)
	}
	now := time.Now()
	start, end := paidPeriod(pay, shop, sub, now, options)
	histStart := start
	plan, period := pay.Plan, pay.Period
	if sub != nil && sub.PeriodEnd.After(now) &&
		((pay.Kind == "switch" && sub.Period == month) || (pay.Recurring && pay.Period == month && sub.Period == year)) {
		overlap, err := tx.HasOverlappingPayments(ctx, pay, sub.PeriodEnd)
		if err != nil {
			return fmt.Errorf("check for overlapping paid periods: %w", err)
		}
		if overlap && pay.Recurring {
			// Год уже начался. Оплаченный месяц добавляется после него.
			plan, period = sub.Plan, sub.Period
			histStart = sub.PeriodEnd
			start, end = sub.PeriodStart, histStart.AddDate(0, 0, options.Days(false))
		}
		if overlap && !pay.Recurring {
			// Неиспользованные дни нового автопродления добавляются к году.
			creditStart := sub.PeriodStart
			if now.After(creditStart) {
				creditStart = now
			}
			end = end.Add(sub.PeriodEnd.Sub(creditStart))
		}
	}
	until, err := tx.UpsertPaidSubscription(ctx, PaidSubscription{
		ShopID: pay.ShopID, Plan: plan, Period: period, PeriodStart: start, PeriodEnd: end,
		PaymentMethodID: paymentMethodID, Recurring: pay.Recurring,
	})
	if err != nil {
		return fmt.Errorf("upsert subscription: %w", err)
	}
	if err := tx.SetShopPlanPeriod(ctx, pay.ShopID, plan, until, false); err != nil {
		return fmt.Errorf("set shop paid: %w", err)
	}
	if pay.Kind == "upgrade" {
		histStart = pay.CreatedAt
	}
	if err := tx.SetPaymentPeriod(ctx, pay.ID, histStart, until); err != nil {
		return fmt.Errorf("set payment period: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}

	// Письмо подтверждает только зафиксированную оплату.
	if customer, err := s.Repository.GetCustomer(ctx, shop.OwnerID); err == nil && customer.Email != nil && *customer.Email != "" {
		tpl := notification.PaymentSucceeded(options.SiteURL, shop.Name, notification.PlanName(pay.Plan), pay.Amount, until.Format("02.01.2006"))
		msg := notification.Message{To: *customer.Email, Subject: tpl.Subject, Text: tpl.Text, HTML: tpl.HTML}
		if err := s.Mail.Send(ctx, msg); err != nil {
			s.Log.Error("enqueue email failed", "to", msg.To, "error", err)
		}
	}
	s.Log.Info("payment succeeded", "shop_id", pay.ShopID, "plan", pay.Plan, "kind", pay.Kind, "paid_until", until)
	return nil
}

// paidPeriod сохраняет текущие границы при повышении тарифа, начинает годовой
// период сразу при переходе с месяца и продлевает действующий период иначе.
func paidPeriod(pay Payment, shop Shop, sub *Subscription, now time.Time, options Options) (time.Time, time.Time) {
	if pay.Kind == "upgrade" && sub != nil {
		return sub.PeriodStart, sub.PeriodEnd
	}
	if pay.Kind == "switch" {
		return now, now.AddDate(0, 0, options.Days(true))
	}
	start := now
	if sub != nil && sub.Status != expired && sub.PeriodEnd.After(start) {
		start = sub.PeriodEnd
	}
	if shop.TrialEndsAt != nil && shop.TrialEndsAt.After(start) {
		start = *shop.TrialEndsAt
	}
	return start, start.AddDate(0, 0, options.Days(pay.Period == year))
}

func (s *Service) settlePaymentCanceled(ctx context.Context, remote payment.Payment) error {
	_, err := s.Repository.SettlePayment(ctx, remote.ID, payment.StatusCanceled)
	if errors.Is(err, application.ErrNotFound) {
		if _, lookupErr := s.Repository.GetPaymentByProvider(ctx, remote.ID); lookupErr == nil {
			return nil
		}
		return errUnknownPayment
	}
	if err != nil {
		return fmt.Errorf("settle canceled payment: %w", err)
	}
	return nil
}
