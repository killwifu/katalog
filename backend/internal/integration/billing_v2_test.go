package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"katalog/backend/internal/billing"
	"katalog/backend/internal/config"
	"katalog/backend/internal/tasks"
)

// Тарифы v2 (макет 18 · «Подписка»). Цены тестового конфига: standard 390,
// pro 890, business 1 690 ₽/мес; месяц — 30 дней, год — 365 дней и −25%.

type quoteJSON struct {
	Action    string    `json:"action"`
	Kind      string    `json:"kind"`
	Period    string    `json:"period"`
	AmountRub int64     `json:"amount_rub"`
	Days      int       `json:"days"`
	PeriodEnd time.Time `json:"period_end"`
}

func getQuote(c *client, shopID, plan, period string) quoteJSON {
	c.t.Helper()
	var q quoteJSON
	c.mustJSON("GET", "/api/v1/shops/"+shopID+"/billing/quote?plan="+plan+"&period="+period, nil, http.StatusOK, &q)
	return q
}

func subscribe(c *client, shopID, plan, period string) string {
	c.t.Helper()
	var sub struct {
		PaymentID string `json:"payment_id"`
		Scheduled bool   `json:"scheduled"`
	}
	c.mustJSON("POST", "/api/v1/shops/"+shopID+"/billing/subscribe",
		map[string]string{"plan": plan, "period": period}, http.StatusOK, &sub)
	return sub.PaymentID
}

// paidShop — магазин на оплаченном помесячном тарифе, до конца периода
// daysLeft дней (+1 час, чтобы округление вверх дало ровно daysLeft).
func paidShop(t *testing.T, c *client, plan string, daysLeft int, pm string) shopJSON {
	t.Helper()
	shop := createShop(c)
	end := time.Now().Add(time.Duration(daysLeft)*24*time.Hour - time.Hour)
	mustExec(t, "UPDATE shops SET plan = $2, paid_until = $3 WHERE id = $1", shop.ID, plan, end)
	mustExec(t, `INSERT INTO subscriptions (shop_id, plan, status, period_start, period_end, payment_method_id)
		VALUES ($1, $2, 'active', $3::timestamptz - interval '30 days', $3, $4)`, shop.ID, plan, end, pm)
	return shop
}

func payByOurID(c *client, paymentID string) {
	c.t.Helper()
	postWebhook(c, ykNotification("payment.succeeded", env.yk.succeedByOurID(c.t, paymentID)), http.StatusOK)
}

func ykAmount(t *testing.T, paymentID string) string {
	t.Helper()
	env.yk.mu.Lock()
	defer env.yk.mu.Unlock()
	for _, p := range env.yk.payments {
		if p.Metadata["payment_id"] == paymentID {
			return p.Amount.Value
		}
	}
	t.Fatalf("payment %s not found in fake yookassa", paymentID)
	return ""
}

func TestFirstStandardMonthOffer(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	other := createShop(c)

	t.Setenv("BILLING_FIRST_STANDARD_MONTH_SHOP_ID", shop.ID)
	original := env.app.Cfg.Billing
	env.app.Cfg.Billing = config.Load().Billing
	env.app.Cfg.Billing.ReceiptVATCode = original.ReceiptVATCode
	t.Cleanup(func() { env.app.Cfg.Billing = original })

	if q := getQuote(c, other.ID, "standard", "month"); q.AmountRub != 390 {
		t.Fatalf("other store quote is %d ₽, want 390 ₽", q.AmountRub)
	}
	if q := getQuote(c, shop.ID, "standard", "year"); q.AmountRub != 3510 {
		t.Fatalf("annual quote is %d ₽, want 3510 ₽", q.AmountRub)
	}
	if q := getQuote(c, shop.ID, "standard", "month"); q.AmountRub != 10 {
		t.Fatalf("first month quote is %d ₽, want 10 ₽", q.AmountRub)
	}

	canceledID := subscribe(c, shop.ID, "standard", "month")
	postWebhook(c, ykNotification("payment.canceled", env.yk.cancelByOurID(t, canceledID)), http.StatusOK)
	paymentID := subscribe(c, shop.ID, "standard", "month")
	if paymentID == canceledID {
		t.Fatal("canceled payment must be replaced")
	}
	env.yk.mu.Lock()
	raw := env.yk.requests[paymentID]
	env.yk.mu.Unlock()
	var request billing.CreatePaymentRequest
	if err := json.Unmarshal(raw, &request); err != nil {
		t.Fatalf("decode YooKassa request: %v", err)
	}
	if request.Amount.Value != "10.00" || request.Receipt == nil ||
		len(request.Receipt.Items) != 1 || request.Receipt.Items[0].Amount != request.Amount {
		t.Fatalf("payment and receipt must both be for 10 ₽: %+v", request)
	}
	payByOurID(c, paymentID)
	if b := getBilling(c, shop.ID); b.Plan != "standard" || b.Subscription == nil || b.Subscription.AutoRenew {
		t.Fatalf("after payment: %+v", b)
	}
	if q := getQuote(c, shop.ID, "standard", "year"); q.AmountRub != 3500 {
		t.Fatalf("annual quote after discounted month: %+v, want 3500 ₽", q)
	}

	mustExec(t, "UPDATE shops SET plan = 'free', paid_until = NULL WHERE id = $1", shop.ID)
	mustExec(t, "UPDATE subscriptions SET status = 'expired' WHERE shop_id = $1", shop.ID)
	if q := getQuote(c, shop.ID, "standard", "month"); q.AmountRub != 390 {
		t.Fatalf("next month is %d ₽, want 390 ₽", q.AmountRub)
	}
}

// TestUpgradeProration: переход выше — доплата разницы за оставшиеся дни,
// дата следующего списания не меняется: (1 690 − 890) ÷ 30 × 9 = 240 ₽.
func TestUpgradeProration(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 9, "pm-up-1")
	before := getBilling(c, shop.ID)

	q := getQuote(c, shop.ID, "business", "month")
	if q.Action != "pay" || q.Kind != "upgrade" || q.Days != 9 || q.AmountRub != 240 {
		t.Fatalf("quote: %+v, want pay/upgrade 9 days 240 ₽", q)
	}
	pid := subscribe(c, shop.ID, "business", "month")
	if got := ykAmount(t, pid); got != "240.00" {
		t.Fatalf("yookassa amount %s, want 240.00", got)
	}
	payByOurID(c, pid)

	b := getBilling(c, shop.ID)
	if b.Plan != "business" || b.Subscription.Plan != "business" {
		t.Fatalf("after upgrade: %+v", b)
	}
	if !b.Subscription.PeriodEnd.Equal(before.Subscription.PeriodEnd) {
		t.Fatalf("upgrade moved period_end: %s -> %s", before.Subscription.PeriodEnd, b.Subscription.PeriodEnd)
	}

	// История: доплата отдельной строкой, с прежним тарифом.
	var hist struct {
		Payments []struct {
			Plan      string  `json:"plan"`
			FromPlan  *string `json:"from_plan"`
			Kind      string  `json:"kind"`
			AmountRub int64   `json:"amount_rub"`
			Status    string  `json:"status"`
			PeriodEnd *string `json:"period_end"`
		} `json:"payments"`
	}
	c.mustJSON("GET", "/api/v1/shops/"+shop.ID+"/billing/payments", nil, http.StatusOK, &hist)
	if len(hist.Payments) != 1 {
		t.Fatalf("history: %+v", hist.Payments)
	}
	h := hist.Payments[0]
	if h.Kind != "upgrade" || h.FromPlan == nil || *h.FromPlan != "pro" || h.AmountRub != 240 ||
		h.Status != "succeeded" || h.PeriodEnd == nil {
		t.Fatalf("history row: %+v", h)
	}
}

// TestSwitchToYear: переход с помесячной на годовую — год начинается сразу,
// остаток месяца засчитан: 8 010 − 890 ÷ 30 × 9 = 7 743 ₽.
func TestSwitchToYear(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 9, "pm-year-1")

	q := getQuote(c, shop.ID, "pro", "year")
	if q.Action != "pay" || q.Kind != "switch" || q.AmountRub != 7743 {
		t.Fatalf("quote: %+v, want pay/switch 7743 ₽", q)
	}
	payByOurID(c, subscribe(c, shop.ID, "pro", "year"))
	b := getBilling(c, shop.ID)
	if b.Plan != "pro" || b.Subscription.Period != "year" {
		t.Fatalf("after switch: %+v", b.Subscription)
	}
	if d := time.Until(b.Subscription.PeriodEnd) - 365*24*time.Hour; d < -time.Hour || d > time.Hour {
		t.Fatalf("year period_end %s, want ~now+365d", b.Subscription.PeriodEnd)
	}
	// Тот же тариф и период — это текущий тариф.
	if q := getQuote(c, shop.ID, "pro", "year"); q.Action != "current" {
		t.Fatalf("quote for current plan: %+v", q)
	}
	// С бесплатного годовая оплата — полная цена за год.
	other := newClient(t)
	registerUser(other)
	free := createShop(other)
	if q := getQuote(other, free.ID, "standard", "year"); q.Action != "pay" || q.AmountRub != 3510 {
		t.Fatalf("free -> standard yearly: %+v, want 3510 ₽", q)
	}
}

// TestDowngradeScheduled: переход ниже — с конца оплаченного периода,
// без оплаты; при автосписании берётся цена нового тарифа.
func TestDowngradeScheduled(t *testing.T) {
	ctx := context.Background()
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-down-1")

	if q := getQuote(c, shop.ID, "standard", "month"); q.Action != "schedule" {
		t.Fatalf("quote standard: %+v, want schedule", q)
	}
	subscribe(c, shop.ID, "standard", "month")
	b := getBilling(c, shop.ID)
	if b.Plan != "pro" || b.Subscription.NextPlan == nil || *b.Subscription.NextPlan != "standard" {
		t.Fatalf("after scheduling: plan %s, sub %+v", b.Plan, b.Subscription)
	}

	if err := env.processor.HandleBillingRenew(ctx, tasks.NewBillingRenew()); err != nil {
		t.Fatalf("renew: %v", err)
	}
	var providerID, plan string
	if err := env.pool.QueryRow(ctx,
		"SELECT provider_payment_id, plan::text FROM payments WHERE shop_id = $1 AND recurring", shop.ID).
		Scan(&providerID, &plan); err != nil {
		t.Fatalf("recurring payment: %v", err)
	}
	p := env.yk.get(t, providerID)
	if plan != "standard" || p.Amount.Value != "390.00" {
		t.Fatalf("renewal charged %s for %s, want 390.00 for standard", p.Amount.Value, plan)
	}
	postWebhook(c, ykNotification("payment.succeeded", p), http.StatusOK)
	b = getBilling(c, shop.ID)
	if b.Plan != "standard" || b.Subscription.NextPlan != nil {
		t.Fatalf("after renewal: plan %s, sub %+v", b.Plan, b.Subscription)
	}

	// На Бесплатный = отключить автопродление; включить обратно — без оплаты.
	subscribe(c, shop.ID, "free", "month")
	if b := getBilling(c, shop.ID); b.Subscription.Status != "canceled" || b.Subscription.AutoRenew {
		t.Fatalf("after downgrade to free: %+v", b.Subscription)
	}
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/resume", nil, http.StatusNoContent, nil)
	if b := getBilling(c, shop.ID); b.Subscription.Status != "active" || !b.Subscription.AutoRenew {
		t.Fatalf("after resume: %+v", b.Subscription)
	}
}

// TestRenewalFailedNoRetry: автосписание не прошло — повторов нет, тариф
// заканчивается в срок, аккаунт на Бесплатном; строка «Не прошёл» в истории.
func TestRenewalFailedNoRetry(t *testing.T) {
	ctx := context.Background()
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-fail-1")

	if err := env.processor.HandleBillingRenew(ctx, tasks.NewBillingRenew()); err != nil {
		t.Fatalf("renew: %v", err)
	}
	var providerID string
	if err := env.pool.QueryRow(ctx,
		"SELECT provider_payment_id FROM payments WHERE shop_id = $1 AND recurring", shop.ID).Scan(&providerID); err != nil {
		t.Fatalf("recurring payment: %v", err)
	}
	postWebhook(c, ykNotification("payment.canceled", env.yk.get(t, providerID)), http.StatusOK)

	if err := env.processor.HandleBillingRenew(ctx, tasks.NewBillingRenew()); err != nil {
		t.Fatalf("renew 2: %v", err)
	}
	var n int
	if err := env.pool.QueryRow(ctx, "SELECT count(*) FROM payments WHERE shop_id = $1", shop.ID).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("payments after failed renewal: %d, want 1 (no retry)", n)
	}

	mustExec(t, "UPDATE subscriptions SET period_end = now() - interval '1 minute' WHERE shop_id = $1", shop.ID)
	mustExec(t, "UPDATE shops SET paid_until = now() - interval '1 minute' WHERE id = $1", shop.ID)
	if err := env.processor.HandleBillingLifecycle(ctx, tasks.NewBillingLifecycle()); err != nil {
		t.Fatalf("lifecycle: %v", err)
	}
	if b := getBilling(c, shop.ID); b.Plan != "free" || b.Subscription.Status != "expired" {
		t.Fatalf("after failed renewal: %+v", b)
	}
}

// TestFailedManualPayment: отменённая оплата — плашка «Оплата не прошла».
func TestFailedManualPayment(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	pid := subscribe(c, shop.ID, "pro", "month")
	postWebhook(c, ykNotification("payment.canceled", env.yk.cancelByOurID(t, pid)), http.StatusOK)
	b := getBilling(c, shop.ID)
	if b.Plan != "free" || b.FailedPayment == nil || b.FailedPayment.Plan != "pro" {
		t.Fatalf("failed payment not reported: %+v", b)
	}
}

// TestTrial: пробный «Про» 7 дней без карты, один раз на аккаунт; оплата
// во время пробного начинается после него; по окончании — Бесплатный.
func TestTrial(t *testing.T) {
	ctx := context.Background()
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	if b := getBilling(c, shop.ID); !b.TrialAvailable {
		t.Fatal("trial not offered to a new shop")
	}
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/trial", nil, http.StatusNoContent, nil)
	b := getBilling(c, shop.ID)
	if b.Plan != "pro" || b.TrialEndsAt == nil || b.TrialAvailable {
		t.Fatalf("after trial start: %+v", b)
	}
	if status, body := c.do("POST", "/api/v1/shops/"+shop.ID+"/billing/trial", nil); status != http.StatusConflict ||
		!strings.Contains(string(body), "trial_unavailable") {
		t.Fatalf("second trial: %d %s", status, body)
	}
	// Аналитика на пробном доступна.
	c.mustJSON("GET", "/api/v1/shops/"+shop.ID+"/stats?days=7", nil, http.StatusOK, nil)

	for _, attempt := range []struct{ method, path string }{
		{"GET", "/quote?plan=pro&period=month"},
		{"POST", "/subscribe"},
	} {
		var payload any
		if attempt.method == "POST" {
			payload = map[string]string{"plan": "pro"}
		}
		status, body := c.do(attempt.method, "/api/v1/shops/"+shop.ID+"/billing"+attempt.path, payload)
		if status != http.StatusConflict || !strings.Contains(string(body), "trial_active") {
			t.Fatalf("%s %s during trial: %d %s", attempt.method, attempt.path, status, body)
		}
	}

	// Не оплатили — 7 дней прошли, аккаунт на Бесплатном.
	mustExec(t, "UPDATE shops SET paid_until = now() - interval '1 minute', trial_ends_at = now() - interval '1 minute' WHERE id = $1", shop.ID)
	if err := env.processor.HandleBillingLifecycle(ctx, tasks.NewBillingLifecycle()); err != nil {
		t.Fatalf("lifecycle: %v", err)
	}
	if b := getBilling(c, shop.ID); b.Plan != "free" || b.TrialAvailable || b.TrialEndsAt == nil {
		t.Fatalf("after trial end: %+v", b)
	}
	payByOurID(c, subscribe(c, shop.ID, "pro", "month"))
	b = getBilling(c, shop.ID)
	if b.Plan != "pro" || b.Subscription == nil || time.Until(b.Subscription.PeriodEnd) < 29*24*time.Hour {
		t.Fatalf("after purchase at the end of the trial: %+v", b)
	}
}

func TestTrialSingleUsePerAccount(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	first, second := createShop(c), createShop(c)

	var wg sync.WaitGroup
	results := make(chan string, 2)
	for _, shop := range []shopJSON{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, body := c.do("POST", "/api/v1/shops/"+shop.ID+"/billing/trial", nil)
			switch status {
			case http.StatusNoContent:
				results <- shop.ID
			case http.StatusConflict:
			default:
				t.Errorf("trial: %d %s", status, body)
			}
		}()
	}
	wg.Wait()
	close(results)
	if len(results) != 1 {
		t.Fatalf("trial activated on %d shops, want one", len(results))
	}
	used, unused := <-results, second.ID
	if used == second.ID {
		unused = first.ID
	}
	if getBilling(c, unused).TrialAvailable {
		t.Error("second shop advertises trial even though the owner used it")
	}
	c.mustJSON("DELETE", "/api/v1/shops/"+used, nil, http.StatusNoContent, nil)
	c.mustJSON("POST", "/api/v1/shops/"+unused+"/billing/trial", nil, http.StatusConflict, nil)
}

// TestFreePlanRestrictions: на Бесплатном аналитика и включение водяного
// знака закрыты на сервере (403 с кодом), не только в кабинете.
func TestFreePlanRestrictions(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	album := createAlbum(c, shop.ID)
	wmSettings := map[string]any{"settings": map[string]any{
		"watermark": map[string]any{"enabled": true, "text": "shop", "opacity": 0.5, "position": "br"},
	}}
	albumWM := map[string]any{"watermark": map[string]any{"enabled": true, "position": "br"}}

	for _, probe := range []struct {
		method, path string
		body         any
		code         string
	}{
		{"GET", "/api/v1/shops/" + shop.ID + "/stats?days=7", nil, "analytics_plan_required"},
		{"GET", "/api/v1/shops/" + shop.ID + "/albums/" + album.ID + "/stats", nil, "analytics_plan_required"},
		{"PATCH", "/api/v1/shops/" + shop.ID, wmSettings, "watermark_plan_required"},
		{"PATCH", "/api/v1/shops/" + shop.ID + "/albums/" + album.ID, albumWM, "watermark_plan_required"},
		{"POST", "/api/v1/shops/" + shop.ID + "/albums", map[string]any{"title": "x", "watermark": albumWM["watermark"]}, "watermark_plan_required"},
		{"PATCH", "/api/v1/shops/" + shop.ID + "/albums/" + album.ID, map[string]any{"password": "secret1"}, "password_plan_required"},
	} {
		status, body := c.do(probe.method, probe.path, probe.body)
		if status != http.StatusForbidden || !strings.Contains(string(body), probe.code) {
			t.Errorf("%s %s on free: %d %s, want 403 %s", probe.method, probe.path, status, body, probe.code)
		}
	}

	// На платном — можно; после перехода на Бесплатный включённый знак
	// остаётся и сохранение прочих настроек не ломается.
	mustExec(t, "UPDATE shops SET plan = 'standard' WHERE id = $1", shop.ID)
	c.mustJSON("GET", "/api/v1/shops/"+shop.ID+"/stats?days=7", nil, http.StatusOK, nil)
	c.mustJSON("PATCH", "/api/v1/shops/"+shop.ID, wmSettings, http.StatusOK, nil)
	mustExec(t, "UPDATE shops SET plan = 'free' WHERE id = $1", shop.ID)
	c.mustJSON("PATCH", "/api/v1/shops/"+shop.ID, wmSettings, http.StatusOK, nil)
}
