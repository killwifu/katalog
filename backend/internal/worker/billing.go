package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"katalog/backend/internal/billing"
	"katalog/backend/internal/db"
	"katalog/backend/internal/mail"
)

// HandleBillingLifecycle — окончание оплаты или пробного периода: аккаунт
// переходит на Бесплатный, витрина работает, контент не трогается
// (макет 18 · «Платный тариф закончился»). Идемпотентен: повторный запуск
// не находит магазинов для перевода.
func (p *Processor) HandleBillingLifecycle(ctx context.Context, _ *asynq.Task) error {
	ended, err := p.Q.ExpirePaidShops(ctx)
	if err != nil {
		return fmt.Errorf("expire paid shops: %w", err)
	}
	if err := p.Q.ExpireSubscriptions(ctx); err != nil {
		return fmt.Errorf("expire subscriptions: %w", err)
	}
	// Письмо — после смены тарифа. Сбой отправки не откатывает биллинг.
	for _, s := range ended {
		p.mailOwner(ctx, s.OwnerID, mail.PlanEnded(s.Name, p.Cfg.SiteURL, s.Slug))
	}
	p.notifyStorageLimits(ctx)

	p.Log.Info("billing lifecycle done", "ended", len(ended))
	return nil
}

// mailOwner отправляет письмо владельцу магазина. Письмо — не критичный
// путь: сбой логируем и идём дальше, иначе одна недоставка остановит
// обработку остальных магазинов.
func (p *Processor) mailOwner(ctx context.Context, ownerID uuid.UUID, tpl mail.Template) {
	user, err := p.Q.GetUserByID(ctx, ownerID)
	if err != nil {
		p.Log.Error("load owner for email", "owner_id", ownerID, "error", err)
		return
	}
	if user.Email == nil || *user.Email == "" {
		return
	}
	if err := p.Mail.Send(ctx, mail.Message{
		To:      *user.Email,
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
func (p *Processor) notifyStorageLimits(ctx context.Context) {
	for _, plan := range []string{"standard", "pro", "business"} {
		limits := p.Cfg.Billing.Limits(plan)
		if limits.MaxStorage <= 0 {
			continue
		}
		shops, err := p.Q.ShopsNearStorageLimit(ctx, limits.MaxStorage)
		if err != nil {
			p.Log.Error("shops near storage limit", "plan", plan, "error", err)
			continue
		}
		for _, s := range shops {
			if s.Email == nil || *s.Email == "" {
				continue
			}
			tpl := mail.QuotaWarning(s.Name, p.Cfg.SiteURL, s.StorageUsed, limits.MaxStorage)
			if err := p.Mail.Send(ctx, mail.Message{To: *s.Email, Subject: tpl.Subject, Text: tpl.Text, HTML: tpl.HTML}); err != nil {
				p.Log.Error("send quota warning", "shop_id", s.ID, "error", err)
			}
		}
	}
}

// HandleBillingRenew — рекуррентные списания: по каждой активной подписке
// с сохранённым способом оплаты, истекающей в ближайшие сутки, создаётся
// автосписание в ЮKassa. Продление произойдёт по вебхуку payment.succeeded.
// Одна попытка на период (повторов нет — см. ListSubscriptionsToRenew),
// idempotence-key = id нашей записи платежа. Запланированный переход ниже
// (next_plan/next_period) применяется здесь: списывается цена нового тарифа.
func (p *Processor) HandleBillingRenew(ctx context.Context, _ *asynq.Task) error {
	if !p.Billing.Enabled() {
		return nil
	}
	cutoff := pgtype.Timestamptz{Time: time.Now().Add(-billing.ManualCheckoutAbandonAge), Valid: true}
	subs, err := p.Q.ListSubscriptionsToRenew(ctx, db.ListSubscriptionsToRenewParams{UnboundCutoff: cutoff})
	if err != nil {
		return fmt.Errorf("list subscriptions to renew: %w", err)
	}
	var charged int
	for _, candidate := range subs {
		pay, sub, err := p.reserveRenewal(ctx, candidate.ShopID, cutoff)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("reserve renewal for shop %s: %w", candidate.ShopID, err)
		}
		yk, err := p.sendRenewal(ctx, pay.ShopID, pay.ID)
		if err != nil && !billing.IsPaymentRejected(err) {
			p.Log.Warn("renew: charge result unknown, awaiting reconciliation", "payment_id", pay.ID, "error", err)
			continue
		}
		if err != nil {
			// Платёж закрывается; повторов нет — тариф закончится в срок.
			if _, serr := p.Q.CancelUnboundPayment(ctx, pay.ID); serr != nil {
				p.Log.Error("renew: cancel failed payment", "payment_id", pay.ID, "error", serr)
			}
			p.Log.Error("renew: yookassa charge failed", "shop_id", sub.ShopID, "error", err)
			// Продавцу нужно действие, а не диагноз: письмо говорит, что
			// делать и до какого числа действует тариф.
			if shop, serr := p.Q.GetShopByID(ctx, sub.ShopID); serr == nil {
				p.mailOwner(ctx, shop.OwnerID,
					mail.ChargeFailed(shop.Name, p.Cfg.SiteURL, sub.PeriodEnd.Time.Format("02.01.2006")))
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
func (p *Processor) reserveRenewal(ctx context.Context, shopID uuid.UUID, cutoff pgtype.Timestamptz) (db.Payment, db.Subscription, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return db.Payment{}, db.Subscription{}, fmt.Errorf("begin renewal transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := p.Q.WithTx(tx)
	if err := q.LockShopBilling(ctx, shopID); err != nil {
		return db.Payment{}, db.Subscription{}, fmt.Errorf("lock renewal: %w", err)
	}

	subs, err := q.ListSubscriptionsToRenew(ctx, db.ListSubscriptionsToRenewParams{
		ShopID: uuid.NullUUID{UUID: shopID, Valid: true}, UnboundCutoff: cutoff,
	})
	if err != nil {
		return db.Payment{}, db.Subscription{}, fmt.Errorf("recheck due subscription: %w", err)
	}
	if len(subs) == 0 {
		return db.Payment{}, db.Subscription{}, pgx.ErrNoRows
	}
	sub := subs[0]
	plan, period := sub.Plan, sub.Period
	if sub.NextPlan.Valid {
		plan, period = sub.NextPlan.ShopPlan, sub.NextPeriod.BillingPeriod
	}
	price := p.Cfg.Billing.Price(string(plan), period == db.BillingPeriodYear)
	if price <= 0 {
		p.Log.Warn("skip renew: plan has no price", "shop_id", shopID, "plan", plan)
		return db.Payment{}, db.Subscription{}, pgx.ErrNoRows
	}
	id := uuid.New()
	request, err := json.Marshal(billing.CreatePaymentRequest{
		Amount:          billing.Amount{Value: billing.FormatKopecks(price), Currency: "RUB"},
		Capture:         true,
		Description:     fmt.Sprintf("Продление тарифа «%s»", mail.PlanName(string(plan))),
		PaymentMethodID: *sub.PaymentMethodID,
		Metadata:        map[string]string{"payment_id": id.String(), "shop_id": shopID.String()},
	})
	if err != nil {
		return db.Payment{}, db.Subscription{}, fmt.Errorf("encode recurring payment request: %w", err)
	}
	pay, err := q.CreatePayment(ctx, db.CreatePaymentParams{
		ID:              uuid.NullUUID{UUID: id, Valid: true},
		ShopID:          shopID,
		Plan:            plan,
		Amount:          price,
		Currency:        "RUB",
		Recurring:       true,
		Period:          period,
		Kind:            "period",
		CheckoutRequest: request,
	})
	if err != nil {
		return db.Payment{}, db.Subscription{}, fmt.Errorf("create recurring payment: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return db.Payment{}, db.Subscription{}, fmt.Errorf("commit recurring payment: %w", err)
	}
	return pay, sub, nil
}

// sendRenewal держит замок магазина на одном соединении. Отметка отправки
// фиксируется до POST, а отмена ждёт освобождения замка даже после коммита.
func (p *Processor) sendRenewal(ctx context.Context, shopID, paymentID uuid.UUID) (billing.Payment, error) {
	conn, err := p.Pool.Acquire(ctx)
	if err != nil {
		return billing.Payment{}, fmt.Errorf("acquire renewal connection: %w", err)
	}
	q := db.New(conn)
	locked := false
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if locked && q.UnlockShopBillingSession(cleanup, shopID) == nil {
			conn.Release()
		} else {
			// При неизвестном результате нельзя вернуть соединение с
			// потенциально удерживаемым замком в пул.
			_ = conn.Hijack().Close(cleanup)
		}
	}()
	if err := q.LockShopBillingSession(ctx, shopID); err != nil {
		return billing.Payment{}, fmt.Errorf("lock billing: %w", err)
	}
	locked = true
	pay, err := q.GetPaymentByID(ctx, paymentID)
	if err != nil {
		return billing.Payment{}, fmt.Errorf("load renewal attempt: %w", err)
	}
	if pay.Status != db.PaymentStatusPending || pay.ProviderPaymentID != nil || len(pay.CheckoutRequest) == 0 {
		return billing.Payment{}, nil
	}
	authorized, err := q.CheckRenewalAuthorization(ctx, db.CheckRenewalAuthorizationParams{
		ShopID: shopID, RenewalCreatedAt: pay.CreatedAt,
		UnboundCutoff: pgtype.Timestamptz{Time: time.Now().Add(-billing.ManualCheckoutAbandonAge), Valid: true},
	})
	if err != nil {
		return billing.Payment{}, fmt.Errorf("check renewal authorization: %w", err)
	}
	if !authorized.Bool || time.Since(pay.CreatedAt.Time) >= billing.PaymentRetryWindow {
		if !pay.RenewalDispatched {
			_, err = q.CancelUnboundPayment(ctx, pay.ID)
		}
		return billing.Payment{}, err
	}
	marked, err := q.MarkRenewalDispatched(ctx, pay.ID)
	if err != nil {
		return billing.Payment{}, fmt.Errorf("mark renewal dispatched: %w", err)
	}
	if marked == 0 {
		return billing.Payment{}, nil
	}

	remote, err := p.Billing.CreatePaymentJSON(ctx, pay.ID.String(), pay.CheckoutRequest)
	if err != nil {
		return billing.Payment{}, err
	}
	if !remote.MatchesAttempt(pay.ID.String(), pay.ShopID.String(), pay.Amount, pay.Currency) {
		return billing.Payment{}, errors.New("provider response does not match recurring payment")
	}
	if err := q.SetPaymentProvider(ctx, db.SetPaymentProviderParams{ID: pay.ID, ProviderPaymentID: &remote.ID}); err != nil {
		return billing.Payment{}, fmt.Errorf("bind recurring payment: %w", err)
	}
	return remote, nil
}
