package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/notification"
	"katalog/backend/internal/payment"
)

// BillingLifecycle — окончание оплаты или пробного периода: аккаунт
// переходит на Бесплатный, витрина работает, контент не трогается
// (макет 18 · «Платный тариф закончился»). Идемпотентен: повторный запуск
// не находит магазинов для перевода.
func (p *Service) BillingLifecycle(ctx context.Context) error {
	ended, err := p.Renewals.ExpirePaidShops(ctx)
	if err != nil {
		return fmt.Errorf("expire paid shops: %w", err)
	}
	if err := p.Renewals.ExpireSubscriptions(ctx); err != nil {
		return fmt.Errorf("expire subscriptions: %w", err)
	}
	// Письмо — после смены тарифа. Сбой отправки не откатывает биллинг.
	for _, s := range ended {
		p.mailOwner(ctx, s.OwnerID, notification.PlanEnded(s.Name, p.Cfg.SiteURL, s.Slug))
	}
	p.notifyStorageLimits(ctx)

	p.Log.Info("billing lifecycle done", "ended", len(ended))
	return nil
}

// mailOwner отправляет письмо владельцу магазина. Письмо — не критичный
// путь: сбой логируем и идём дальше, иначе одна недоставка остановит
// обработку остальных магазинов.
func (p *Service) mailOwner(ctx context.Context, ownerID uuid.UUID, tpl notification.Template) {
	email, err := p.Renewals.GetOwnerEmail(ctx, ownerID)
	if err != nil {
		p.Log.Error("load owner for email", "owner_id", ownerID, "error", err)
		return
	}
	if email == nil || *email == "" {
		return
	}
	if err := p.Mail.Send(ctx, notification.Message{
		To:      *email,
		Subject: tpl.Subject,
		Text:    tpl.Text,
		HTML:    tpl.HTML,
	}); err != nil {
		p.Log.Error("send owner email", "owner_id", ownerID, "subject", tpl.Subject, "error", err)
	}
}

// notifyStorageLimits предупреждает о заканчивающемся месте один раз за
// прогон, а не на каждую загрузку: письмо на каждый файл — верный способ
// научить продавца не читать наши письма.
func (p *Service) notifyStorageLimits(ctx context.Context) {
	for _, plan := range []string{"standard", "pro", "business"} {
		maxStorage := p.Cfg.PlanStorageLimit(plan)
		if maxStorage <= 0 {
			continue
		}
		shops, err := p.Renewals.ShopsNearStorageLimit(ctx, maxStorage)
		if err != nil {
			p.Log.Error("shops near storage limit", "plan", plan, "error", err)
			continue
		}
		for _, s := range shops {
			if s.Email == nil || *s.Email == "" {
				continue
			}
			tpl := notification.QuotaWarning(s.Name, p.Cfg.SiteURL, s.StorageUsed, maxStorage)
			if err := p.Mail.Send(ctx, notification.Message{To: *s.Email, Subject: tpl.Subject, Text: tpl.Text, HTML: tpl.HTML}); err != nil {
				p.Log.Error("send quota warning", "shop_id", s.ID, "error", err)
			}
		}
	}
}

// BillingRenew — рекуррентные списания: по каждой активной подписке
// с сохранённым способом оплаты, истекающей в ближайшие сутки, создаётся
// автосписание в ЮKassa. Продление произойдёт по вебхуку payment.succeeded.
// Одна попытка на период (повторов нет — см. ListSubscriptionsToRenew),
// idempotence-key = id нашей записи платежа. Запланированный переход ниже
// (next_plan/next_period) применяется здесь: списывается цена нового тарифа.
func (p *Service) BillingRenew(ctx context.Context) error {
	if !p.Billing.Enabled() {
		return nil
	}
	cutoff := time.Now().Add(-payment.ManualCheckoutAbandonAge)
	subs, err := p.Renewals.ListSubscriptionsToRenew(ctx, cutoff)
	if err != nil {
		return fmt.Errorf("list subscriptions to renew: %w", err)
	}
	var charged int
	for _, candidate := range subs {
		pay, sub, err := p.reserveRenewal(ctx, candidate.ShopID, cutoff)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("reserve renewal for shop %s: %w", candidate.ShopID, err)
		}
		yk, err := p.sendRenewal(ctx, pay.ShopID, pay.ID)
		if err != nil && !errors.Is(err, payment.ErrRejected) {
			p.Log.Warn("renew: charge result unknown, awaiting reconciliation", "payment_id", pay.ID, "error", err)
			continue
		}
		if err != nil {
			// Платёж закрывается; повторов нет — тариф закончится в срок.
			if _, serr := p.Renewals.CancelUnboundPayment(ctx, pay.ID); serr != nil {
				p.Log.Error("renew: cancel failed payment", "payment_id", pay.ID, "error", serr)
			}
			p.Log.Error("renew: yookassa charge failed", "shop_id", sub.ShopID, "error", err)
			// Продавцу нужно действие, а не диагноз: письмо говорит, что
			// делать и до какого числа действует тариф.
			if shop, serr := p.Media.GetShopByID(ctx, sub.ShopID); serr == nil {
				p.mailOwner(ctx, shop.OwnerID,
					notification.ChargeFailed(shop.Name, p.Cfg.SiteURL, sub.PeriodEnd.Format("02.01.2006")))
			}
			continue
		}
		if yk.ID != "" {
			charged++
		}
	}
	p.Log.Info("billing renew done", "due", len(subs), "charged", charged)
	return nil
}

// reserveRenewal повторно проверяет срок и предыдущие попытки уже под замком
// магазина. Параллельные доставки задачи не должны создавать два платежа
// на один период. Запись фиксируется до обращения к ЮKassa.
func (p *Service) reserveRenewal(ctx context.Context, shopID uuid.UUID, cutoff time.Time) (RenewalAttempt, RenewingSubscription, error) {
	return p.Renewals.ReserveRenewal(ctx, shopID, cutoff, func(sub RenewingSubscription) (RenewalAttempt, error) {
		plan, period := sub.Plan, sub.Period
		if sub.NextPlan != nil {
			plan, period = *sub.NextPlan, sub.NextPeriod
		}
		price := p.Cfg.PlanPrice(plan, period == "year")
		if price <= 0 {
			p.Log.Warn("skip renew: plan has no price", "shop_id", shopID, "plan", plan)
			return RenewalAttempt{}, ErrNotFound
		}
		id := uuid.New()
		request, err := p.Billing.EncodePayment(payment.Request{
			Amount: price, Currency: "RUB",
			Description:     fmt.Sprintf("Продление тарифа «%s»", notification.PlanName(plan)),
			PaymentMethodID: sub.PaymentMethodID,
			Metadata:        map[string]string{"payment_id": id.String(), "shop_id": shopID.String()},
		})
		if err != nil {
			return RenewalAttempt{}, fmt.Errorf("encode recurring payment request: %w", err)
		}
		return RenewalAttempt{
			ID: id, ShopID: shopID, Plan: plan, Period: period, Amount: price,
			Currency: "RUB", CheckoutRequest: request,
		}, nil
	})
}

// sendRenewal держит замок магазина на одном соединении. Отметка отправки
// фиксируется до POST, а отмена ждёт освобождения замка даже после коммита.
func (p *Service) sendRenewal(ctx context.Context, shopID, paymentID uuid.UUID) (payment.Payment, error) {
	var remote payment.Payment
	err := p.Renewals.WithRenewalLock(ctx, shopID, func(q RenewalDispatch) error {
		pay, err := q.GetRenewalAttempt(ctx, paymentID)
		if err != nil {
			return fmt.Errorf("load renewal attempt: %w", err)
		}
		if pay.Status != payment.StatusPending || pay.ProviderPaymentID != nil || len(pay.CheckoutRequest) == 0 {
			return nil
		}
		authorized, err := q.CheckRenewalAuthorization(ctx, shopID, pay.CreatedAt, time.Now().Add(-payment.ManualCheckoutAbandonAge))
		if err != nil {
			return fmt.Errorf("check renewal authorization: %w", err)
		}
		if !authorized || time.Since(pay.CreatedAt) >= payment.PaymentRetryWindow {
			if !pay.RenewalDispatched {
				_, err = q.CancelUnboundPayment(ctx, pay.ID)
			}
			return err
		}
		marked, err := q.MarkRenewalDispatched(ctx, pay.ID)
		if err != nil {
			return fmt.Errorf("mark renewal dispatched: %w", err)
		}
		if marked == 0 {
			return nil
		}

		result, err := p.Billing.CreatePaymentJSON(ctx, pay.ID.String(), pay.CheckoutRequest)
		if err != nil {
			return err
		}
		if !result.MatchesAttempt(pay.ID.String(), pay.ShopID.String(), pay.Amount, pay.Currency) {
			return errors.New("provider response does not match recurring payment")
		}
		if err := q.BindRemotePayment(ctx, pay.ID, result.ID); err != nil {
			return fmt.Errorf("bind recurring payment: %w", err)
		}
		remote = result
		return nil
	})
	return remote, err
}
