package jobs

import (
	"context"
	"fmt"
	"time"

	"katalog/backend/internal/payment"
)

const (
	// stuckPaymentMinutes — с какого возраста платёж считается зависшим.
	// Пятнадцати минут хватает и на оплату картой, и на доставку
	// уведомления; всё, что дольше, стоит перепроверить.
	stuckPaymentMinutes = 15
	// orphanPaymentHours — платёж без provider_payment_id: строку завели,
	// а до ЮKassa запрос не дошёл (или ответ потерялся). Списывать по нему
	// нечего, но он блокирует продление, поэтому закрываем.
	orphanPaymentHours = 2
)

// BillingReconcile — сверка зависших платежей с ЮKassa.
//
// Расчёт платежа запускает вебхук. Если уведомление не дошло — а ретраи
// ЮKassa не вечны, — платёж остаётся в pending навсегда: деньги списаны,
// подписка не продлена, и следующее списание не начнётся, потому что
// незакрытый платёж его блокирует. Магазин тихо уезжает в grace, а потом
// скрывается, хотя карта продавца рабочая.
//
// Задача спрашивает у ЮKassa статус платежа и доставляет финальное
// состояние через тот же вебхук. Если ответ об автосписании потерялся
// до привязки id, в пределах срока идемпотентности можно повторить запрос
// с тем же ключом и телом.
func (p *Service) BillingReconcile(ctx context.Context) error {
	if !p.Billing.Enabled() {
		return nil
	}
	stuck, err := p.Renewals.ListStuckPayments(ctx, stuckPaymentMinutes,
		time.Now().Add(-payment.PaymentRetryWindow), time.Now().Add(-payment.ManualCheckoutAbandonAge))
	if err != nil {
		return fmt.Errorf("list stuck payments: %w", err)
	}
	var checked, settled, closed int
	for _, pay := range stuck {
		log := p.Log.With("payment_id", pay.ID, "shop_id", pay.ShopID)
		if err := p.Renewals.MarkPaymentReconcileChecked(ctx, pay.ID); err != nil {
			log.Error("reconcile: mark attempt failed", "error", err)
		}

		if pay.ProviderPaymentID == nil && (!pay.Recurring || len(pay.CheckoutRequest) == 0) {
			if time.Since(pay.CreatedAt) < orphanPaymentHours*time.Hour {
				continue
			}
			n, err := p.Renewals.CancelUnboundPayment(ctx, pay.ID)
			if err != nil {
				log.Error("reconcile: cancel orphan payment failed", "error", err)
				continue
			}
			if n > 0 {
				closed++
				log.Warn("reconcile: payment without provider id closed")
			}
			continue
		}

		checked++
		remote, err := p.reconcileRemotePayment(ctx, pay)
		if err != nil {
			log.Error("reconcile: recover payment failed", "error", err)
			continue
		}
		if remote.ID == "" {
			continue
		}
		if remote.Status != payment.StatusSucceeded && remote.Status != payment.StatusCanceled {
			log.Info("reconcile: payment still in flight", "status", remote.Status)
			continue
		}
		if err := p.PaymentEvents.Redeliver(ctx, remote.ID, remote.Status); err != nil {
			log.Error("reconcile: redeliver notification failed", "status", remote.Status, "error", err)
			continue
		}
		settled++
		log.Warn("reconcile: settled payment missed by webhook", "status", remote.Status)
	}
	p.Log.Info("billing reconcile done",
		"stuck", len(stuck), "checked", checked, "settled", settled, "closed", closed)
	return nil
}

func (p *Service) reconcileRemotePayment(ctx context.Context, pay StuckPayment) (payment.Payment, error) {
	if pay.ProviderPaymentID != nil {
		return p.Billing.GetPayment(ctx, *pay.ProviderPaymentID)
	}
	return p.sendRenewal(ctx, pay.ShopID, pay.ID)
}
