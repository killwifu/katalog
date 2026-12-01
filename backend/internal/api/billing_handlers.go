package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"katalog/backend/internal/billing"
	"katalog/backend/internal/config"
	"katalog/backend/internal/db"
	"katalog/backend/internal/mail"
)

// Хендлеры тарифов и платежей. Поток оплаты:
// subscribe -> платёж в ЮKassa -> redirect на confirmation_url ->
// вебхук payment.succeeded -> подписка активна, план и paid_until на магазине.
//
// Модель (макет 18 · «Подписка»): 4 тарифа, оплата за месяц или год (−25%),
// переход выше — доплата разницы по дням до конца периода, переход ниже —
// с конца оплаченного периода, окончание оплаты — переход на Бесплатный.

// billingPlanIDs — тарифы по возрастанию: индекс — уровень тарифа.
var billingPlanIDs = []string{"free", "standard", "pro", "business"}

func planRank(plan string) int {
	for i, id := range billingPlanIDs {
		if id == plan {
			return i
		}
	}
	return -1
}

type planInfo struct {
	ID         string `json:"id"`
	MaxPhotos  int64  `json:"max_photos"`
	MaxStorage int64  `json:"max_storage"`
	PriceRub   int64  `json:"price_rub"`
	// PriceYearRub — цена за год со скидкой 25%.
	PriceYearRub int64 `json:"price_year_rub"`
}

type subscriptionInfo struct {
	Plan       string    `json:"plan"`
	Status     string    `json:"status"`
	Period     string    `json:"period"`
	PeriodEnd  time.Time `json:"period_end"`
	AutoRenew  bool      `json:"auto_renew"`
	CanResume  bool      `json:"can_resume"`
	NextPlan   *string   `json:"next_plan"`
	NextPeriod *string   `json:"next_period"`
}

type failedPaymentInfo struct {
	Plan   string `json:"plan"`
	Period string `json:"period"`
}

type billingResponse struct {
	Plan         string     `json:"plan"`
	BillingState string     `json:"billing_state"`
	PaidUntil    *time.Time `json:"paid_until"`
	// TrialEndsAt — когда кончится (или кончился) пробный «Про»; null — не брали.
	TrialEndsAt *time.Time `json:"trial_ends_at"`
	// TrialAvailable — пробный период ещё можно включить.
	TrialAvailable bool `json:"trial_available"`
	Usage          struct {
		Photos      int64 `json:"photos"`
		StorageUsed int64 `json:"storage_used"`
		TrashPhotos int64 `json:"trash_photos"`
		TrashBytes  int64 `json:"trash_bytes"`
	} `json:"usage"`
	Limits       planInfo          `json:"limits"`
	Subscription *subscriptionInfo `json:"subscription"`
	Plans        []planInfo        `json:"plans"`
	// FailedPayment — последняя оплата продавца не прошла (сутки после
	// попытки): кабинет показывает плашку «Оплата не прошла».
	FailedPayment *failedPaymentInfo `json:"failed_payment"`
}

func (a *API) toPlanInfo(id string) planInfo {
	l := a.Cfg.Billing.Limits(id)
	return planInfo{
		ID:           id,
		MaxPhotos:    l.MaxPhotos,
		MaxStorage:   l.MaxStorage,
		PriceRub:     l.PriceKopecks / 100,
		PriceYearRub: a.Cfg.Billing.Price(id, true) / 100,
	}
}

// loadSubscription — подписка магазина или nil, если её не было.
func loadSubscription(ctx context.Context, q *db.Queries, shopID uuid.UUID) (*db.Subscription, error) {
	sub, err := q.GetSubscriptionByShop(ctx, shopID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

// handleGetBilling — тариф, лимиты, использование и подписка магазина.
func (a *API) handleGetBilling(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	photos, err := a.Q.CountShopPhotos(r.Context(), shop.ID)
	if err != nil {
		a.internalError(w, "count shop photos", err)
		return
	}
	trash, err := a.Q.TrashUsage(r.Context(), shop.ID)
	if err != nil {
		a.internalError(w, "trash usage", err)
		return
	}
	sub, err := loadSubscription(r.Context(), a.Q, shop.ID)
	if err != nil {
		a.internalError(w, "load subscription", err)
		return
	}

	resp := billingResponse{
		Plan:         string(shop.Plan),
		BillingState: string(shop.BillingState),
		Limits:       a.toPlanInfo(string(shop.Plan)),
		Plans:        make([]planInfo, 0, len(billingPlanIDs)),
	}
	// Пробный тариф не предлагается после оплаты этой витрины или
	// использования пробного периода на аккаунте.
	if shop.Plan == db.ShopPlanFree && !shop.TrialEndsAt.Valid && sub == nil {
		used, err := a.Q.HasUsedTrial(r.Context(), shop.OwnerID)
		if err != nil {
			a.internalError(w, "load account trial usage", err)
			return
		}
		resp.TrialAvailable = !used
	}
	if shop.PaidUntil.Valid {
		resp.PaidUntil = &shop.PaidUntil.Time
	}
	if shop.TrialEndsAt.Valid {
		resp.TrialEndsAt = &shop.TrialEndsAt.Time
	}
	resp.Usage.Photos = photos
	resp.Usage.StorageUsed = shop.StorageUsed
	resp.Usage.TrashPhotos = trash.Photos
	resp.Usage.TrashBytes = trash.Bytes
	for _, id := range billingPlanIDs {
		resp.Plans = append(resp.Plans, a.toPlanInfo(id))
	}
	if sub != nil {
		info := &subscriptionInfo{
			Plan:      string(sub.Plan),
			Status:    string(sub.Status),
			Period:    string(sub.Period),
			PeriodEnd: sub.PeriodEnd.Time,
			AutoRenew: sub.Status == db.SubscriptionStatusActive && sub.PaymentMethodID != nil && !sub.AutoRenewDisabled,
			CanResume: sub.Status == db.SubscriptionStatusCanceled && sub.PaymentMethodID != nil && sub.PeriodEnd.Time.After(time.Now()),
		}
		if sub.NextPlan.Valid {
			np, npd := string(sub.NextPlan.ShopPlan), string(sub.NextPeriod.BillingPeriod)
			info.NextPlan, info.NextPeriod = &np, &npd
		}
		resp.Subscription = info
	}

	last, err := a.Q.LastManualPayment(r.Context(), shop.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		a.internalError(w, "last payment", err)
		return
	}
	if err == nil && last.Status == db.PaymentStatusCanceled && time.Since(last.CreatedAt.Time) < 24*time.Hour {
		resp.FailedPayment = &failedPaymentInfo{Plan: string(last.Plan), Period: string(last.Period)}
	}
	writeJSON(w, http.StatusOK, resp)
}

// planQuote — что произойдёт при выборе тарифа и периода.
type planQuote struct {
	// Action: pay — нужна оплата; schedule — переход ниже с конца периода
	// (без оплаты); current — текущий тариф; trial_active — оплата после пробного.
	Action string `json:"action"`
	// Kind — вид платежа для pay: period / upgrade / switch.
	Kind          string `json:"kind,omitempty"`
	Plan          string `json:"plan"`
	Period        string `json:"period"`
	AmountKopecks int64  `json:"-"`
	AmountRub     int64  `json:"amount_rub"`
	// Days — за сколько оставшихся дней доплата (upgrade) или зачёт (switch).
	Days int `json:"days"`
	// PeriodEnd — до какого числа будет оплачен тариф (pay) или когда
	// вступит в силу переход ниже (schedule).
	PeriodEnd time.Time `json:"period_end"`
	// FromPlan — текущий оплаченный тариф (для upgrade/switch).
	FromPlan string `json:"from_plan,omitempty"`
}

// roundRub округляет копейки до целых рублей: доплаты по дням дают дробные
// суммы, а продавцу показываем и списываем рубли.
func roundRub(k int64) int64 {
	return (k + 50) / 100 * 100
}

// paidPeriodActive — у магазина идёт оплаченный период этой подписки.
func paidPeriodActive(shop db.Shop, sub *db.Subscription, now time.Time) bool {
	return sub != nil && sub.Status != db.SubscriptionStatusExpired &&
		sub.PeriodEnd.Time.After(now) && shop.Plan == sub.Plan
}

const firstStandardMonthKopecks = 1000

// quotePlan считает переход на тариф plan с периодом year. Одна функция
// для предпросмотра (модалка с суммой) и для оплаты: сумма в модалке и
// в ЮKassa не может разойтись.
func (a *API) quotePlan(ctx context.Context, queries *db.Queries, shop db.Shop, sub *db.Subscription, plan string, year bool, now time.Time) (planQuote, error) {
	bc := a.Cfg.Billing
	period := string(db.BillingPeriodMonth)
	if year {
		period = string(db.BillingPeriodYear)
	}
	q := planQuote{Plan: plan, Period: period}

	if !paidPeriodActive(shop, sub, now) {
		if plan == "free" {
			q.Action = "current"
			if shop.Plan != db.ShopPlanFree {
				// Пробный период: «Про» и так закончится сам.
				q.Action, q.PeriodEnd = "schedule", shop.PaidUntil.Time
			}
			return q, nil
		}
		if shop.TrialEndsAt.Valid && shop.TrialEndsAt.Time.After(now) {
			q.Action = "trial_active"
			return q, nil
		}
		q.Action, q.Kind = "pay", "period"
		q.AmountKopecks = bc.Price(plan, year)
		if sub == nil && plan == string(db.ShopPlanStandard) && !year && shop.ID.String() == bc.FirstStandardMonthShopID {
			q.AmountKopecks = min(q.AmountKopecks, firstStandardMonthKopecks)
		}
		q.PeriodEnd = now.AddDate(0, 0, bc.Days(year))
		q.AmountRub = q.AmountKopecks / 100
		return q, nil
	}

	cur := string(sub.Plan)
	curYear := sub.Period == db.BillingPeriodYear
	end := sub.PeriodEnd.Time
	days := int(math.Ceil(end.Sub(now).Hours() / 24))
	q.FromPlan = cur
	switch {
	case planRank(plan) < planRank(cur) || (plan == cur && curYear && !year):
		q.Action, q.PeriodEnd = "schedule", end
	case plan == cur && year == curYear:
		q.Action, q.PeriodEnd = "current", end
	case !curYear && year:
		// На год: годовой период начинается сразу, оставшиеся дни месяца
		// засчитываются: 8 010 − 890 ÷ 30 × 9 = 7 743 ₽.
		creditPrice := bc.Price(cur, false)
		discounted, err := queries.HasFirstStandardMonthPayment(ctx, db.HasFirstStandardMonthPaymentParams{
			ShopID: shop.ID, PeriodStart: sub.PeriodStart, PeriodEnd: sub.PeriodEnd, Amount: firstStandardMonthKopecks,
		})
		if err != nil {
			return planQuote{}, fmt.Errorf("check first month price: %w", err)
		}
		if discounted {
			creditPrice -= max(0, bc.Price(string(db.ShopPlanStandard), false)-firstStandardMonthKopecks)
		}
		credit := creditPrice * int64(days) / int64(bc.Days(false))
		q.Action, q.Kind, q.Days = "pay", "switch", days
		q.AmountKopecks = roundRub(bc.Price(plan, true) - credit)
		q.PeriodEnd = now.AddDate(0, 0, config.YearDays)
	default:
		// Выше в том же периоде: разница до конца оплаченного периода по
		// дням, дата списания не меняется: (1 690 − 890) ÷ 30 × 9 = 240 ₽.
		q.Period = string(sub.Period)
		diff := bc.Price(plan, curYear) - bc.Price(cur, curYear)
		q.Action, q.Kind, q.Days = "pay", "upgrade", days
		q.AmountKopecks = roundRub(diff * int64(days) / int64(bc.Days(curYear)))
		q.PeriodEnd = end
	}
	if q.Action == "pay" && q.AmountKopecks < 100 {
		q.AmountKopecks = 100 // ЮKassa не принимает нулевой платёж
	}
	q.AmountRub = q.AmountKopecks / 100
	return q, nil
}

type subscribeRequest struct {
	Plan   string `json:"plan"`
	Period string `json:"period"`
}

// parsePlanChoice — тариф и период из запроса; пустой период — месяц.
func parsePlanChoice(w http.ResponseWriter, plan, period string) (bool, bool) {
	if planRank(plan) < 0 {
		apiError(w, http.StatusBadRequest, "invalid_plan", "plan must be one of: free, standard, pro, business")
		return false, false
	}
	switch period {
	case "", "month":
		return false, true
	case "year":
		return true, true
	}
	apiError(w, http.StatusBadRequest, "invalid_period", "period must be month or year")
	return false, false
}

// handleQuoteBilling — предпросмотр перехода: сумма к оплате, дни, даты.
func (a *API) handleQuoteBilling(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	year, ok := parsePlanChoice(w, r.URL.Query().Get("plan"), r.URL.Query().Get("period"))
	if !ok {
		return
	}
	sub, err := loadSubscription(r.Context(), a.Q, shop.ID)
	if err != nil {
		a.internalError(w, "load subscription", err)
		return
	}
	q, err := a.quotePlan(r.Context(), a.Q, shop, sub, r.URL.Query().Get("plan"), year, time.Now())
	if err != nil {
		a.internalError(w, "quote plan", err)
		return
	}
	if q.Action == "trial_active" {
		writeTrialActive(w)
		return
	}
	writeJSON(w, http.StatusOK, q)
}

func writeTrialActive(w http.ResponseWriter) {
	apiError(w, http.StatusConflict, "trial_active", "paid checkout is available after the trial")
}

type subscribeResponse struct {
	PaymentID       string `json:"payment_id,omitempty"`
	ConfirmationURL string `json:"confirmation_url,omitempty"`
	// Scheduled — переход ниже запланирован на конец периода, оплаты нет.
	Scheduled bool `json:"scheduled"`
}

// handleSubscribe — смена тарифа. Выше или новый период — платёж ЮKassa и
// confirmation_url для redirect (активация — только по вебхуку). Ниже —
// запланировать переход на конец оплаченного периода.
func (a *API) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	var req subscribeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	year, ok := parsePlanChoice(w, req.Plan, req.Period)
	if !ok {
		return
	}
	sub, err := loadSubscription(r.Context(), a.Q, shop.ID)
	if err != nil {
		a.internalError(w, "load subscription", err)
		return
	}
	q, err := a.quotePlan(r.Context(), a.Q, shop, sub, req.Plan, year, time.Now())
	if err != nil {
		a.internalError(w, "quote plan", err)
		return
	}

	switch q.Action {
	case "trial_active":
		writeTrialActive(w)
		return
	case "current":
		apiError(w, http.StatusConflict, "plan_is_current", "this plan is already active")
		return
	case "schedule":
		switch {
		case sub != nil && req.Plan == "free":
			err = a.cancelSubscription(r.Context(), shop.ID)
		case sub != nil && paidPeriodActive(shop, sub, time.Now()):
			_, err = a.Q.ScheduleSubscriptionChange(r.Context(), db.ScheduleSubscriptionChangeParams{
				ShopID:     shop.ID,
				NextPlan:   db.ShopPlan(req.Plan),
				NextPeriod: db.BillingPeriod(q.Period),
			})
		}
		if err != nil {
			a.internalError(w, "schedule plan change", err)
			return
		}
		writeJSON(w, http.StatusOK, subscribeResponse{Scheduled: true})
		return
	}

	vatCode := a.Cfg.Billing.ReceiptVATCode
	if !a.Billing.Enabled() || vatCode < 1 || vatCode > 12 {
		apiError(w, http.StatusServiceUnavailable, "billing_unavailable", "payments or receipt VAT are not configured")
		return
	}
	a.handleManualCheckout(w, r, shop.ID, q.Plan, q.Period)
}

func periodLabel(period string) string {
	if period == string(db.BillingPeriodYear) {
		return "год"
	}
	return "месяц"
}

// handleStartTrial — пробный «Про» на 7 дней без карты, один раз на аккаунт.
func (a *API) handleStartTrial(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	ctx := r.Context()
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		a.internalError(w, "start trial transaction", err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := a.Q.WithTx(tx)
	if err := q.LockShopBilling(ctx, shop.ID); err != nil {
		a.internalError(w, "lock trial", err)
		return
	}
	_, err = getPendingCheckout(ctx, q, shop.ID)
	if err == nil {
		apiError(w, http.StatusConflict, "payment_pending", "complete the pending payment before starting the trial")
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		a.internalError(w, "check checkout before trial", err)
		return
	}
	n, err := q.ClaimAccountTrial(ctx, shop.OwnerID)
	if err == nil && n > 0 {
		n, err = q.StartTrial(ctx, shop.ID)
	}
	if err != nil {
		a.internalError(w, "start trial", err)
		return
	}
	if n == 0 {
		apiError(w, http.StatusConflict, "trial_unavailable", "trial is available once per account and only on the free plan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		a.internalError(w, "commit trial", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleResumeSubscription — включить автопродление обратно, без оплаты.
func (a *API) handleResumeSubscription(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	n, err := a.Q.ResumeSubscription(r.Context(), shop.ID)
	if err != nil {
		a.internalError(w, "resume subscription", err)
		return
	}
	if n == 0 {
		apiError(w, http.StatusConflict, "resume_unavailable",
			"auto-renewal can be resumed only for an unexpired subscription with a saved payment method")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type paymentInfo struct {
	ID          string     `json:"id"`
	CreatedAt   time.Time  `json:"created_at"`
	Plan        string     `json:"plan"`
	FromPlan    *string    `json:"from_plan"`
	Kind        string     `json:"kind"`
	Period      string     `json:"period"`
	AmountRub   int64      `json:"amount_rub"`
	Status      string     `json:"status"`
	Recurring   bool       `json:"recurring"`
	PeriodStart *time.Time `json:"period_start"`
	PeriodEnd   *time.Time `json:"period_end"`
}

// handleListPayments — история платежей, новые сверху.
func (a *API) handleListPayments(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	rows, err := a.Q.ListPayments(r.Context(), shop.ID)
	if err != nil {
		a.internalError(w, "list payments", err)
		return
	}
	out := make([]paymentInfo, 0, len(rows))
	for _, p := range rows {
		info := paymentInfo{
			ID:        p.ID.String(),
			CreatedAt: p.CreatedAt.Time,
			Plan:      string(p.Plan),
			Kind:      p.Kind,
			Period:    string(p.Period),
			AmountRub: p.Amount / 100,
			Status:    string(p.Status),
			Recurring: p.Recurring,
		}
		if p.FromPlan.Valid {
			fp := string(p.FromPlan.ShopPlan)
			info.FromPlan = &fp
		}
		if p.PeriodStart.Valid {
			info.PeriodStart = &p.PeriodStart.Time
		}
		if p.PeriodEnd.Valid {
			info.PeriodEnd = &p.PeriodEnd.Time
		}
		out = append(out, info)
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": out})
}

// handleCancelSubscription — отключает автопродление; тариф действует
// до конца оплаченного периода. Идемпотентен.
func (a *API) handleCancelSubscription(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	if err := a.cancelSubscription(r.Context(), shop.ID); err != nil {
		a.internalError(w, "cancel subscription", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) cancelSubscription(ctx context.Context, shopID uuid.UUID) error {
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin cancellation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := a.Q.WithTx(tx)
	if err := q.LockShopBilling(ctx, shopID); err != nil {
		return fmt.Errorf("lock billing: %w", err)
	}
	if _, err := q.CancelSubscription(ctx, shopID); err != nil {
		return err
	}
	if err := q.CancelUndispatchedRenewals(ctx, shopID); err != nil {
		return fmt.Errorf("cancel undispatched renewals: %w", err)
	}
	return tx.Commit(ctx)
}

// yooKassaNotification — тело вебхука ЮKassa.
type yooKassaNotification struct {
	Type   string          `json:"type"`
	Event  string          `json:"event"`
	Object billing.Payment `json:"object"`
}

// handleYooKassaWebhook — приём уведомлений ЮKassa о статусах платежей.
// Уведомления не подписаны, поэтому статус перепроверяется прямым запросом
// GET /payments/{id} к ЮKassa — обрабатывается только подтверждённый статус.
// Идемпотентность: SettlePayment переводит платёж из pending ровно один раз,
// повторная доставка того же события — no-op с 200.
func (a *API) handleYooKassaWebhook(w http.ResponseWriter, r *http.Request) {
	if !a.Billing.Enabled() {
		apiError(w, http.StatusServiceUnavailable, "billing_unavailable", "payments are not configured")
		return
	}
	var note yooKassaNotification
	if !decodeExternalJSON(w, r, &note) {
		return
	}
	if note.Object.ID == "" {
		apiError(w, http.StatusBadRequest, "invalid_notification", "object.id is required")
		return
	}
	verified, err := a.Billing.GetPayment(r.Context(), note.Object.ID)
	if err != nil {
		// Не 2xx -> ЮKassa доставит уведомление повторно.
		a.Log.Error("webhook: verify payment failed", "provider_payment_id", note.Object.ID, "error", err)
		apiError(w, http.StatusBadGateway, "payment_provider_error", "cannot verify payment")
		return
	}

	err = a.settleVerifiedPayment(r.Context(), verified)
	if errors.Is(err, errUnknownPayment) {
		bound, bindErr := a.bindVerifiedRecurringPayment(r.Context(), verified)
		if bindErr != nil {
			a.internalError(w, "bind verified recurring payment", bindErr)
			return
		}
		if bound {
			err = a.settleVerifiedPayment(r.Context(), verified)
		}
	}
	if errors.Is(err, errUnknownPayment) {
		// Платёж ещё не привязан у нас (гонка с созданием) — пусть ретраит.
		apiError(w, http.StatusNotFound, "unknown_payment", "payment is not registered yet")
		return
	}
	if err != nil {
		a.internalError(w, "process yookassa webhook", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) settleVerifiedPayment(ctx context.Context, remote billing.Payment) error {
	switch remote.Status {
	case billing.StatusSucceeded:
		return a.settlePaymentSucceeded(ctx, remote)
	case billing.StatusCanceled:
		return a.settlePaymentCanceled(ctx, remote)
	default:
		return nil
	}
}

// bindVerifiedRecurringPayment восстанавливает потерянный ответ на
// автосписание. remote получен напрямую из ЮKassa, не из тела вебхука.
func (a *API) bindVerifiedRecurringPayment(ctx context.Context, remote billing.Payment) (bool, error) {
	id, err := uuid.Parse(remote.Metadata["payment_id"])
	if err != nil {
		return false, nil
	}
	pay, err := a.Q.GetPaymentByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !pay.Recurring || !remote.MatchesAttempt(pay.ID.String(), pay.ShopID.String(), pay.Amount, pay.Currency) {
		return false, nil
	}
	if pay.ProviderPaymentID != nil {
		return *pay.ProviderPaymentID == remote.ID, nil
	}
	n, err := a.Q.BindVerifiedRecurringPayment(ctx, db.BindVerifiedRecurringPaymentParams{
		ID: id, ShopID: pay.ShopID, Amount: pay.Amount, Currency: pay.Currency,
		ProviderPaymentID: &remote.ID, Succeeded: remote.Status == billing.StatusSucceeded,
	})
	if err != nil || n > 0 {
		return n > 0, err
	}
	// Другой обработчик мог уже привязать тот же id.
	linked, err := a.Q.GetPaymentByProviderID(ctx, &remote.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return linked.ID == id, err
}

var errUnknownPayment = errors.New("unknown provider payment")

// settlePaymentSucceeded — атомарно (в транзакции): платёж succeeded,
// подписка создана/продлена, магазин получает план, paid_until и billing_state
// ok (снятие grace/suspended). Повторный вызов по тому же платежу — no-op.
func (a *API) settlePaymentSucceeded(ctx context.Context, p billing.Payment) error {
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := a.Q.WithTx(tx)

	registered, err := q.GetPaymentByProviderID(ctx, &p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errUnknownPayment
	}
	if err != nil {
		return fmt.Errorf("load payment: %w", err)
	}
	if err := q.LockShopBilling(ctx, registered.ShopID); err != nil {
		return fmt.Errorf("lock billing: %w", err)
	}

	pay, err := q.SettlePayment(ctx, db.SettlePaymentParams{
		ProviderPaymentID: &p.ID,
		Status:            db.PaymentStatusSucceeded,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("settle payment: %w", err)
	}

	var paymentMethodID *string
	if pay.Recurring && p.PaymentMethod != nil && p.PaymentMethod.Saved {
		paymentMethodID = &p.PaymentMethod.ID
	}
	shop, err := q.GetShopByID(ctx, pay.ShopID)
	if err != nil {
		return fmt.Errorf("load shop: %w", err)
	}
	sub, err := loadSubscription(ctx, q, pay.ShopID)
	if err != nil {
		return fmt.Errorf("load subscription: %w", err)
	}
	now := time.Now()
	start, end := a.paidPeriod(pay, shop, sub, now)
	histStart := start
	plan, period := pay.Plan, pay.Period
	if sub != nil && sub.PeriodEnd.Time.After(now) &&
		((pay.Kind == "switch" && sub.Period == db.BillingPeriodMonth) ||
			(pay.Recurring && pay.Period == db.BillingPeriodMonth && sub.Period == db.BillingPeriodYear)) {
		overlap, err := q.HasOverlappingMonthlyOrAnnualPayment(ctx, db.HasOverlappingMonthlyOrAnnualPaymentParams{
			ShopID: pay.ShopID, CurrentPeriodEnd: sub.PeriodEnd,
			CheckoutCreatedAt: pay.CreatedAt, Recurring: pay.Recurring,
		})
		if err != nil {
			return fmt.Errorf("check for overlapping paid periods: %w", err)
		}
		if overlap && pay.Recurring {
			// Год уже начался, а плата за месяц пришла позже. Сохраняем
			// годовой тариф и добавляем оплаченный месяц после него.
			plan, period = sub.Plan, sub.Period
			histStart = sub.PeriodEnd.Time
			start, end = sub.PeriodStart.Time, histStart.AddDate(0, 0, a.Cfg.Billing.Days(false))
		}
		if overlap && !pay.Recurring {
			// В цене года уже учли старый остаток месяца. Неиспользованные
			// дни нового автопродления прибавляем к годовому периоду.
			creditStart := sub.PeriodStart.Time
			if now.After(creditStart) {
				creditStart = now
			}
			end = end.Add(sub.PeriodEnd.Time.Sub(creditStart))
		}
	}
	sub2, err := q.UpsertSubscriptionPaid(ctx, db.UpsertSubscriptionPaidParams{
		ShopID:          pay.ShopID,
		Plan:            plan,
		Period:          period,
		PeriodStart:     pgtype.Timestamptz{Time: start, Valid: true},
		PeriodEnd:       pgtype.Timestamptz{Time: end, Valid: true},
		PaymentMethodID: paymentMethodID,
		Recurring:       pay.Recurring,
	})
	if err != nil {
		return fmt.Errorf("upsert subscription: %w", err)
	}
	if err := q.SetShopPaid(ctx, db.SetShopPaidParams{
		ID:        pay.ShopID,
		Plan:      plan,
		PaidUntil: sub2.PeriodEnd,
	}); err != nil {
		return fmt.Errorf("set shop paid: %w", err)
	}
	if pay.Kind == "upgrade" {
		histStart = pay.CreatedAt.Time
	}
	if err := q.SetPaymentPeriod(ctx, db.SetPaymentPeriodParams{
		ID:          pay.ID,
		PeriodStart: pgtype.Timestamptz{Time: histStart, Valid: true},
		PeriodEnd:   sub2.PeriodEnd,
	}); err != nil {
		return fmt.Errorf("set payment period: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}

	// Письмо только после коммита: подтверждать оплату, которая
	// откатилась, хуже, чем не подтвердить её вовсе.
	if user, uerr := a.Q.GetUserByID(ctx, shop.OwnerID); uerr == nil && user.Email != nil {
		tpl := mail.PaymentSucceeded(a.Cfg.SiteURL, shop.Name, mail.PlanName(string(pay.Plan)), pay.Amount,
			sub2.PeriodEnd.Time.Format("02.01.2006"))
		a.sendTemplate(ctx, *user.Email, tpl)
	}
	a.Log.Info("payment succeeded", "shop_id", pay.ShopID, "plan", pay.Plan,
		"kind", pay.Kind, "paid_until", sub2.PeriodEnd.Time)
	return nil
}

// paidPeriod — какой период оплачен платежом:
//   - upgrade: тот же период подписки, меняется только тариф;
//   - switch: годовой период начинается сейчас (остаток месяца засчитан в сумме);
//   - period: продолжает текущий оплаченный период (продление, оплата во
//     время пробного) или начинается сейчас.
func (a *API) paidPeriod(pay db.Payment, shop db.Shop, sub *db.Subscription, now time.Time) (time.Time, time.Time) {
	year := pay.Period == db.BillingPeriodYear
	if pay.Kind == "upgrade" && sub != nil {
		return sub.PeriodStart.Time, sub.PeriodEnd.Time
	}
	if pay.Kind == "switch" {
		return now, now.AddDate(0, 0, config.YearDays)
	}
	start := now
	if sub != nil && sub.Status != db.SubscriptionStatusExpired && sub.PeriodEnd.Time.After(start) {
		start = sub.PeriodEnd.Time
	}
	if shop.TrialEndsAt.Valid && shop.TrialEndsAt.Time.After(start) {
		start = shop.TrialEndsAt.Time
	}
	return start, start.AddDate(0, 0, a.Cfg.Billing.Days(year))
}

// settlePaymentCanceled — фиксирует отменённый платёж. План не меняется;
// если это было автосписание, повторов нет: по окончании периода аккаунт
// перейдёт на Бесплатный (джоб жизненного цикла).
func (a *API) settlePaymentCanceled(ctx context.Context, p billing.Payment) error {
	_, err := a.Q.SettlePayment(ctx, db.SettlePaymentParams{
		ProviderPaymentID: &p.ID,
		Status:            db.PaymentStatusCanceled,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, gerr := a.Q.GetPaymentByProviderID(ctx, &p.ID); gerr == nil {
			return nil
		}
		return errUnknownPayment
	}
	if err != nil {
		return fmt.Errorf("settle canceled payment: %w", err)
	}
	return nil
}

// Ограничения Бесплатного тарифа (макет 18 · «Сравнение тарифов»):
// аналитика, водяной знак и пароли альбомов — только на платных. Проверка
// здесь, а не только в кабинете: иначе ограничение обходится одним запросом.

// requirePaidPlan отвечает 403 с кодом ошибки, если магазин на Бесплатном.
func requirePaidPlan(w http.ResponseWriter, shop db.Shop, code, message string) bool {
	if shop.Plan == db.ShopPlanFree {
		apiError(w, http.StatusForbidden, code, message)
		return false
	}
	return true
}

// watermarkEnabled — включён ли знак: raw — {"enabled": …} знака альбома
// или настройки магазина, если nested (знак лежит в settings.watermark).
func watermarkEnabled(raw []byte, nested bool) bool {
	if len(raw) == 0 {
		return false
	}
	var wm struct {
		Enabled bool `json:"enabled"`
	}
	if nested {
		var s struct {
			Watermark *struct {
				Enabled bool `json:"enabled"`
			} `json:"watermark"`
		}
		if json.Unmarshal(raw, &s) != nil || s.Watermark == nil {
			return false
		}
		return s.Watermark.Enabled
	}
	return json.Unmarshal(raw, &wm) == nil && wm.Enabled
}

// watermarkTurnOnForbidden — на Бесплатном знак нельзя включить. Уже
// включённый на платном знак продолжает работать (витрина не меняется),
// его можно выключить — но не включить снова.
func watermarkTurnOnForbidden(w http.ResponseWriter, shop db.Shop, before, after []byte, nested bool) bool {
	if shop.Plan == db.ShopPlanFree && watermarkEnabled(after, nested) && !watermarkEnabled(before, nested) {
		apiError(w, http.StatusForbidden, "watermark_plan_required",
			"watermark is not available on the free plan")
		return true
	}
	return false
}
