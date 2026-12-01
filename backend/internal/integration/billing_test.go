package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"katalog/backend/internal/billing"
	"katalog/backend/internal/payment"
	"katalog/backend/internal/tasks"
)

// fakeYooKassa — минимальный эмулятор API ЮKassa для интеграционных тестов:
// POST /payments создаёт платёж, GET /payments/{id} отдаёт его состояние.
// Рекуррентный платёж (с payment_method_id) «оплачивается» сразу; обычный
// висит в pending, пока тест не вызовет succeed().
type fakeYooKassa struct {
	mu               sync.Mutex
	seq              int
	payments         map[string]*payment.Payment
	keys             map[string]string
	requests         map[string][]byte
	rejectNextCreate bool
	failNextCreate   bool
	dropNextResponse bool
	srv              *httptest.Server
}

func newFakeYooKassa() *fakeYooKassa {
	f := &fakeYooKassa{
		payments: map[string]*payment.Payment{},
		keys:     map[string]string{},
		requests: map[string][]byte{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeYooKassa) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/payments":
		key := r.Header.Get("Idempotence-Key")
		if f.failNextCreate {
			f.failNextCreate = false
			http.Error(w, "failed before creating payment", http.StatusInternalServerError)
			return
		}
		if f.rejectNextCreate {
			f.rejectNextCreate = false
			http.Error(w, "create rejected", http.StatusBadRequest)
			return
		}
		var req billing.CreatePaymentRequest
		raw, err := io.ReadAll(r.Body)
		if err != nil || key == "" || json.Unmarshal(raw, &req) != nil {
			http.Error(w, "invalid create request", http.StatusBadRequest)
			return
		}
		if id, ok := f.keys[key]; ok {
			if !bytes.Equal(raw, f.requests[key]) {
				http.Error(w, "same idempotence key reused with different body", http.StatusConflict)
				return
			}
			writeFakeJSON(w, f.payments[id])
			return
		}
		f.seq++
		p := &payment.Payment{
			ID:       fmt.Sprintf("yk-%d", f.seq),
			Status:   payment.StatusPending,
			Amount:   req.Amount,
			Metadata: req.Metadata,
		}
		if req.PaymentMethodID != "" {
			// Автосписание по сохранённому способу оплаты проходит сразу,
			// кроме карты «pm-fail…» — по ней банк отказывает.
			p.Status = payment.StatusSucceeded
			if strings.HasPrefix(req.PaymentMethodID, "pm-fail") {
				p.Status = payment.StatusCanceled
			}
			p.PaymentMethod = &payment.PaymentMethod{ID: req.PaymentMethodID, Saved: true}
		} else {
			p.Confirmation = &payment.Confirmation{
				Type:            "redirect",
				ConfirmationURL: "https://yookassa.test/confirm/" + p.ID,
			}
			if req.SavePaymentMethod {
				p.PaymentMethod = &payment.PaymentMethod{ID: "pm-" + p.ID, Saved: false}
			}
		}
		f.payments[p.ID] = p
		f.keys[key] = p.ID
		f.requests[key] = raw
		if f.dropNextResponse {
			f.dropNextResponse = false
			http.Error(w, "result unknown to client", http.StatusInternalServerError)
			return
		}
		writeFakeJSON(w, p)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/payments/"):
		id := strings.TrimPrefix(r.URL.Path, "/payments/")
		p, ok := f.payments[id]
		if !ok {
			http.Error(w, `{"type":"error","code":"not_found"}`, http.StatusNotFound)
			return
		}
		writeFakeJSON(w, p)
	default:
		http.Error(w, "unexpected request: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
	}
}

func writeFakeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// succeedByOurID «оплачивает» pending-платёж, найденный по metadata
// payment_id (id нашей записи payments), и сохраняет способ оплаты.
func (f *fakeYooKassa) succeedByOurID(t *testing.T, ourPaymentID string) *payment.Payment {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.payments {
		if p.Metadata["payment_id"] == ourPaymentID {
			p.Status = payment.StatusSucceeded
			if p.PaymentMethod != nil {
				p.PaymentMethod.Saved = true
			}
			return p
		}
	}
	t.Fatalf("fake yookassa: payment with metadata payment_id=%s not found", ourPaymentID)
	return nil
}

func (f *fakeYooKassa) get(t *testing.T, id string) *payment.Payment {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.payments[id]
	if !ok {
		t.Fatalf("fake yookassa: payment %s not found", id)
	}
	return p
}

// notification — тело вебхука ЮKassa для платежа.
func ykNotification(event string, p *payment.Payment) map[string]any {
	return map[string]any{
		"type":   "notification",
		"event":  event,
		"object": p,
	}
}

// postWebhook доставляет вебхук ЮKassa в API (без сессии, как сама ЮKassa).
func postWebhook(c *client, body map[string]any, wantStatus int) {
	c.t.Helper()
	status, raw := c.do("POST", "/api/v1/billing/webhooks/yookassa", body)
	if status != wantStatus {
		c.t.Fatalf("webhook: status %d, want %d; body: %s", status, wantStatus, raw)
	}
}

type billingJSON struct {
	Plan           string  `json:"plan"`
	BillingState   string  `json:"billing_state"`
	PaidUntil      *string `json:"paid_until"`
	TrialEndsAt    *string `json:"trial_ends_at"`
	TrialAvailable bool    `json:"trial_available"`
	FailedPayment  *struct {
		Plan string `json:"plan"`
	} `json:"failed_payment"`
	Usage struct {
		Photos      int64 `json:"photos"`
		StorageUsed int64 `json:"storage_used"`
	} `json:"usage"`
	Limits struct {
		MaxPhotos  int64 `json:"max_photos"`
		MaxStorage int64 `json:"max_storage"`
	} `json:"limits"`
	Subscription *struct {
		Plan      string    `json:"plan"`
		Status    string    `json:"status"`
		Period    string    `json:"period"`
		PeriodEnd time.Time `json:"period_end"`
		AutoRenew bool      `json:"auto_renew"`
		CanResume bool      `json:"can_resume"`
		NextPlan  *string   `json:"next_plan"`
	} `json:"subscription"`
	Plans []struct {
		ID       string `json:"id"`
		PriceRub int64  `json:"price_rub"`
	} `json:"plans"`
}

func getBilling(c *client, shopID string) billingJSON {
	c.t.Helper()
	var b billingJSON
	c.mustJSON("GET", "/api/v1/shops/"+shopID+"/billing", nil, http.StatusOK, &b)
	return b
}

// TestSubscribeAndWebhook: оплата тарифа через ЮKassa активирует подписку,
// повторная доставка вебхука идемпотентна.
func TestSubscribeAndWebhook(t *testing.T) {
	c := newClient(t)
	owner := registerUser(c)
	shop := createShop(c)

	free := getBilling(c, shop.ID)
	if free.Plan != "free" || free.BillingState != "ok" || free.Subscription != nil {
		t.Fatalf("fresh shop billing: %+v", free)
	}
	if len(free.Plans) != 4 {
		t.Fatalf("plans list: %+v", free.Plans)
	}

	var sub struct {
		PaymentID       string `json:"payment_id"`
		ConfirmationURL string `json:"confirmation_url"`
	}
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/subscribe",
		map[string]string{"plan": "standard"}, http.StatusOK, &sub)
	if sub.ConfirmationURL == "" {
		t.Fatal("subscribe: empty confirmation_url")
	}

	env.yk.mu.Lock()
	request := bytes.Clone(env.yk.requests[sub.PaymentID])
	env.yk.mu.Unlock()
	var fiscal struct {
		Amount  payment.Amount `json:"amount"`
		Receipt *struct {
			Customer struct {
				Email string `json:"email"`
			} `json:"customer"`
			Items []struct {
				Amount         payment.Amount `json:"amount"`
				Quantity       int            `json:"quantity"`
				VATCode        int            `json:"vat_code"`
				PaymentMode    string         `json:"payment_mode"`
				PaymentSubject string         `json:"payment_subject"`
				Measure        string         `json:"measure"`
			} `json:"items"`
			Internet bool `json:"internet"`
		} `json:"receipt"`
	}
	if err := json.Unmarshal(request, &fiscal); err != nil {
		t.Fatalf("decode YooKassa request: %v", err)
	}
	if fiscal.Receipt == nil {
		t.Fatal("YooKassa payment request has no receipt")
	}
	if owner.Email == nil || fiscal.Receipt.Customer.Email != *owner.Email || len(fiscal.Receipt.Items) != 1 || !fiscal.Receipt.Internet {
		t.Fatal("receipt must use the owner email and exactly one internet purchase item")
	}
	item := fiscal.Receipt.Items[0]
	if item.Amount != fiscal.Amount || item.Quantity != 1 || item.VATCode != 1 ||
		item.PaymentMode != "full_payment" || item.PaymentSubject != "service" || item.Measure != "piece" {
		t.Fatalf("invalid receipt item: %+v", item)
	}

	// «Оплата» на стороне ЮKassa + вебхук payment.succeeded.
	p := env.yk.succeedByOurID(t, sub.PaymentID)
	if p.PaymentMethod != nil {
		t.Fatalf("one-time checkout requested saving a payment method: %+v", p.PaymentMethod)
	}
	postWebhook(c, ykNotification("payment.succeeded", p), http.StatusOK)

	paid := getBilling(c, shop.ID)
	if paid.Plan != "standard" || paid.BillingState != "ok" || paid.PaidUntil == nil {
		t.Fatalf("after payment: %+v", paid)
	}
	if paid.Subscription == nil || paid.Subscription.Status != "active" || paid.Subscription.AutoRenew || paid.Subscription.CanResume {
		t.Fatalf("after payment subscription: %+v", paid.Subscription)
	}
	wantEnd := time.Now().Add(30 * 24 * time.Hour)
	if d := paid.Subscription.PeriodEnd.Sub(wantEnd); d < -time.Hour || d > time.Hour {
		t.Fatalf("period_end %s, want ~%s", paid.Subscription.PeriodEnd, wantEnd)
	}

	// Повторная доставка того же вебхука — 200 и никакого второго продления.
	postWebhook(c, ykNotification("payment.succeeded", p), http.StatusOK)
	again := getBilling(c, shop.ID)
	if !again.Subscription.PeriodEnd.Equal(paid.Subscription.PeriodEnd) {
		t.Fatalf("webhook redelivery extended period: %s -> %s",
			paid.Subscription.PeriodEnd, again.Subscription.PeriodEnd)
	}
	if *again.PaidUntil != *paid.PaidUntil {
		t.Fatalf("webhook redelivery moved paid_until: %s -> %s", *paid.PaidUntil, *again.PaidUntil)
	}

	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/resume", nil, http.StatusConflict, nil)

	// Отмена: тариф действует до конца периода, автопродление выключено.
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/cancel", nil, http.StatusNoContent, nil)
	canceled := getBilling(c, shop.ID)
	if canceled.Subscription.Status != "active" || canceled.Subscription.AutoRenew {
		t.Fatalf("after cancel: %+v", canceled.Subscription)
	}
	if canceled.Plan != "standard" || canceled.BillingState != "ok" {
		t.Fatalf("cancel must not drop the plan immediately: %+v", canceled)
	}
}

func TestPendingCheckoutPreventsTrial(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	ourID := subscribe(c, shop.ID, "pro", "month")
	trialPath := "/api/v1/shops/" + shop.ID + "/billing/trial"
	status, body := c.do("POST", trialPath, nil)
	if status != http.StatusConflict || !strings.Contains(string(body), "payment_pending") {
		t.Fatalf("start trial during checkout: %d %s", status, body)
	}

	env.yk.mu.Lock()
	remote := env.yk.payments[env.yk.keys[ourID]]
	remote.Status = payment.StatusCanceled
	env.yk.mu.Unlock()
	postWebhook(c, ykNotification("payment.canceled", remote), http.StatusOK)
	c.mustJSON("POST", trialPath, nil, http.StatusNoContent, nil)
}

// TestBillingTenantIsolation: чужой магазин в биллинговых эндпоинтах — 404.
func TestBillingTenantIsolation(t *testing.T) {
	owner := newClient(t)
	registerUser(owner)
	shop := createShop(owner)

	stranger := newClient(t)
	registerUser(stranger)
	for _, probe := range []struct{ method, path string }{
		{"GET", "/api/v1/shops/" + shop.ID + "/billing"},
		{"POST", "/api/v1/shops/" + shop.ID + "/billing/subscribe"},
		{"POST", "/api/v1/shops/" + shop.ID + "/billing/cancel"},
		{"POST", "/api/v1/shops/" + shop.ID + "/billing/resume"},
		{"POST", "/api/v1/shops/" + shop.ID + "/billing/trial"},
		{"GET", "/api/v1/shops/" + shop.ID + "/billing/quote?plan=pro"},
		{"GET", "/api/v1/shops/" + shop.ID + "/billing/payments"},
	} {
		status, body := stranger.do(probe.method, probe.path, map[string]string{"plan": "standard"})
		if status != http.StatusNotFound {
			t.Fatalf("%s %s: status %d, want 404; body: %s", probe.method, probe.path, status, body)
		}
	}
}

// TestPhotoQuotaExceeded: presign сверх лимита фото тарифа -> мягкий 403.
func TestPhotoQuotaExceeded(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	album := createAlbum(c, shop.ID)

	// Лимит free в тестовом конфиге — 8 фото; слот занимает уже presign.
	for range 8 {
		var pre presignJSON
		c.mustJSON("POST", "/api/v1/uploads/presign",
			map[string]any{"shop_id": shop.ID, "album_id": album.ID, "size": 1000},
			http.StatusOK, &pre)
	}
	status, body := c.do("POST", "/api/v1/uploads/presign",
		map[string]any{"shop_id": shop.ID, "album_id": album.ID, "size": 1000})
	if status != http.StatusForbidden || !strings.Contains(string(body), "photo_quota_exceeded") {
		t.Fatalf("presign over photo quota: status %d, body %s", status, body)
	}
}

// TestBillingLifecycle: оплата истекла -> аккаунт на Бесплатном, витрина
// работает, контент на месте (макет 18 · «Платный тариф закончился»).
func TestBillingLifecycle(t *testing.T) {
	ctx := context.Background()
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	album := createAlbum(c, shop.ID)
	photoID := uploadPhoto(c, shop.ID, album.ID, makeJPEG(t, 320, 240))
	waitPhotoStatus(c, shop.ID, album.ID, photoID, "ready", 60*time.Second)

	// Оплаченный standard, срок истёк час назад.
	mustExec(t, "UPDATE shops SET plan = 'standard', paid_until = now() - interval '1 hour' WHERE id = $1", shop.ID)
	mustExec(t, `INSERT INTO subscriptions (shop_id, plan, status, period_start, period_end)
		VALUES ($1, 'standard', 'canceled', now() - interval '30 days', now() - interval '1 hour')`, shop.ID)

	for run := 1; run <= 2; run++ { // второй запуск ничего не меняет
		if err := env.processor.HandleBillingLifecycle(ctx, tasks.NewBillingLifecycle()); err != nil {
			t.Fatalf("lifecycle run %d: %v", run, err)
		}
		b := getBilling(c, shop.ID)
		if b.Plan != "free" || b.BillingState != "ok" || b.PaidUntil != nil || b.Subscription.Status != "expired" {
			t.Fatalf("after run %d: %+v / sub %+v", run, b, b.Subscription)
		}
	}
	// Витрина работает, фото на месте.
	if status, _ := c.do("GET", "/api/v1/public/shops/"+shop.Slug, nil); status != http.StatusOK {
		t.Fatalf("public shop after plan ended: status %d, want 200", status)
	}
	var photoPage struct {
		Photos []photoJSON `json:"photos"`
	}
	c.mustJSON("GET", "/api/v1/shops/"+shop.ID+"/albums/"+album.ID+"/photos", nil, http.StatusOK, &photoPage)
	if len(photoPage.Photos) != 1 || photoPage.Photos[0].Status != "ready" {
		t.Fatalf("content after plan ended: %+v", photoPage.Photos)
	}
	// Пробный период после платного не предлагается.
	if b := getBilling(c, shop.ID); b.TrialAvailable {
		t.Fatal("trial offered after a paid plan")
	}
	// «Продлить» — оплата того же тарифа, период начинается сейчас.
	var sub struct {
		PaymentID string `json:"payment_id"`
	}
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/subscribe",
		map[string]string{"plan": "standard"}, http.StatusOK, &sub)
	postWebhook(c, ykNotification("payment.succeeded", env.yk.succeedByOurID(t, sub.PaymentID)), http.StatusOK)
	b := getBilling(c, shop.ID)
	if b.Plan != "standard" || b.Subscription.Status != "active" {
		t.Fatalf("after repayment: %+v", b)
	}
	if d := time.Until(b.Subscription.PeriodEnd) - 30*24*time.Hour; d < -time.Hour || d > time.Hour {
		t.Fatalf("repaid period_end %s, want ~now+30d", b.Subscription.PeriodEnd)
	}
}

// TestRecurringRenewal: ежедневный джоб создаёт автосписание по сохранённому
// способу оплаты, вебхук продлевает подписку.
func TestRecurringRenewal(t *testing.T) {
	ctx := context.Background()
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)

	// Активная подписка с сохранённым способом оплаты, истекает через час.
	mustExec(t, "UPDATE shops SET plan = 'standard', paid_until = now() + interval '1 hour' WHERE id = $1", shop.ID)
	mustExec(t, `INSERT INTO subscriptions (shop_id, plan, status, period_start, period_end, payment_method_id)
		VALUES ($1, 'standard', 'active', now() - interval '29 days', now() + interval '1 hour', 'pm-saved-1')`, shop.ID)

	if err := env.processor.HandleBillingRenew(ctx, tasks.NewBillingRenew()); err != nil {
		t.Fatalf("renew run: %v", err)
	}

	// Джоб создал платёж в ЮKassa по payment_method_id (без confirmation).
	var providerID string
	err := env.pool.QueryRow(ctx,
		"SELECT provider_payment_id FROM payments WHERE shop_id = $1 AND recurring", shop.ID).Scan(&providerID)
	if err != nil {
		t.Fatalf("recurring payment row: %v", err)
	}
	p := env.yk.get(t, providerID)
	if p.Status != payment.StatusSucceeded || p.PaymentMethod == nil || p.PaymentMethod.ID != "pm-saved-1" {
		t.Fatalf("recurring yookassa payment: %+v", p)
	}
	if p.Amount.Value != "390.00" {
		t.Fatalf("recurring amount: %s, want 390.00", p.Amount.Value)
	}

	// Повторный запуск джоба не создаёт второго списания (pending-платёж уже есть).
	if err := env.processor.HandleBillingRenew(ctx, tasks.NewBillingRenew()); err != nil {
		t.Fatalf("renew run 2: %v", err)
	}
	var cnt int
	if err := env.pool.QueryRow(ctx,
		"SELECT count(*) FROM payments WHERE shop_id = $1 AND recurring", shop.ID).Scan(&cnt); err != nil {
		t.Fatalf("count recurring payments: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("recurring payments: %d, want 1", cnt)
	}

	// Вебхук продлевает подписку от прежнего period_end.
	postWebhook(c, ykNotification("payment.succeeded", p), http.StatusOK)
	b := getBilling(c, shop.ID)
	if b.BillingState != "ok" || b.Subscription.Status != "active" {
		t.Fatalf("after renewal webhook: %+v", b)
	}
	wantEnd := time.Now().Add(time.Hour + 30*24*time.Hour)
	if d := b.Subscription.PeriodEnd.Sub(wantEnd); d < -time.Hour || d > time.Hour {
		t.Fatalf("renewed period_end %s, want ~%s", b.Subscription.PeriodEnd, wantEnd)
	}
}

// TestWebhookCanceledPayment: отменённый платёж не меняет тариф.
func TestWebhookCanceledPayment(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)

	var sub struct {
		PaymentID string `json:"payment_id"`
	}
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/subscribe",
		map[string]string{"plan": "pro"}, http.StatusOK, &sub)

	// Платёж отменён на стороне ЮKassa (пользователь не оплатил).
	env.yk.mu.Lock()
	var p *payment.Payment
	for _, cand := range env.yk.payments {
		if cand.Metadata["payment_id"] == sub.PaymentID {
			p = cand
			p.Status = payment.StatusCanceled
		}
	}
	env.yk.mu.Unlock()
	if p == nil {
		t.Fatal("payment not found in fake yookassa")
	}

	postWebhook(c, ykNotification("payment.canceled", p), http.StatusOK)
	b := getBilling(c, shop.ID)
	if b.Plan != "free" || b.Subscription != nil {
		t.Fatalf("canceled payment must not activate plan: %+v", b)
	}
	var status string
	if err := env.pool.QueryRow(context.Background(),
		"SELECT status FROM payments WHERE id = $1", sub.PaymentID).Scan(&status); err != nil {
		t.Fatalf("payment row: %v", err)
	}
	if status != "canceled" {
		t.Fatalf("payment status %s, want canceled", status)
	}
}

// TestWebhookUnknownPayment: чужой/несуществующий платёж — не 2xx (ретрай).
func TestWebhookUnknownPayment(t *testing.T) {
	c := newClient(t)
	// Платёж существует в ЮKassa, но не зарегистрирован у нас.
	env.yk.mu.Lock()
	env.yk.seq++
	ghost := &payment.Payment{
		ID:     fmt.Sprintf("yk-ghost-%d", env.yk.seq),
		Status: payment.StatusSucceeded,
		Amount: payment.Amount{Value: "390.00", Currency: "RUB"},
	}
	env.yk.payments[ghost.ID] = ghost
	env.yk.mu.Unlock()

	postWebhook(c, ykNotification("payment.succeeded", ghost), http.StatusNotFound)
}

func mustExec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := env.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// cancelByOurID «отменяет» платёж в фейке по id нашей записи.
func (f *fakeYooKassa) cancelByOurID(t *testing.T, ourPaymentID string) *payment.Payment {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.payments {
		if p.Metadata["payment_id"] == ourPaymentID {
			p.Status = payment.StatusCanceled
			return p
		}
	}
	t.Fatalf("fake yookassa: payment with metadata payment_id=%s not found", ourPaymentID)
	return nil
}

// TestReconcileStuckPayments: недоставленное уведомление ЮKassa больше
// не замораживает магазин.
//
// Расчёт платежа запускает вебхук, и ретраи ЮKassa не вечны. Потерянное
// уведомление оставляло платёж в pending навсегда: деньги списаны, подписка
// не продлена, а следующее списание не начиналось — незакрытый платёж его
// блокировал. Магазин уезжал в grace и скрывался при рабочей карте.
func TestReconcileStuckPayments(t *testing.T) {
	ctx := context.Background()

	t.Run("оплаченный платёж досчитывается", func(t *testing.T) {
		c := newClient(t)
		registerUser(c)
		shop := createShop(c)

		var sub struct {
			PaymentID string `json:"payment_id"`
		}
		c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/subscribe",
			map[string]string{"plan": "pro"}, http.StatusOK, &sub)

		// В ЮKassa платёж прошёл, а уведомление до нас не доехало.
		env.yk.succeedByOurID(t, sub.PaymentID)
		mustExec(t, "UPDATE payments SET created_at = now() - interval '1 hour' WHERE id = $1", sub.PaymentID)

		before := getBilling(c, shop.ID)
		if before.Plan != "free" {
			t.Fatalf("до сверки тариф уже %s — платёж зачёлся сам", before.Plan)
		}

		if err := env.processor.HandleBillingReconcile(ctx, tasks.NewBillingReconcile()); err != nil {
			t.Fatalf("reconcile: %v", err)
		}

		after := getBilling(c, shop.ID)
		if after.Plan != "pro" || after.BillingState != "ok" {
			t.Fatalf("после сверки тариф %s / %s, ожидался pro / ok", after.Plan, after.BillingState)
		}
		var status string
		if err := env.pool.QueryRow(ctx,
			"SELECT status::text FROM payments WHERE id = $1", sub.PaymentID).Scan(&status); err != nil {
			t.Fatalf("read payment: %v", err)
		}
		if status != "succeeded" {
			t.Fatalf("платёж остался в статусе %q", status)
		}
	})

	t.Run("отменённый платёж закрывается", func(t *testing.T) {
		c := newClient(t)
		registerUser(c)
		shop := createShop(c)

		var sub struct {
			PaymentID string `json:"payment_id"`
		}
		c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/subscribe",
			map[string]string{"plan": "standard"}, http.StatusOK, &sub)
		env.yk.cancelByOurID(t, sub.PaymentID)
		mustExec(t, "UPDATE payments SET created_at = now() - interval '1 hour' WHERE id = $1", sub.PaymentID)

		if err := env.processor.HandleBillingReconcile(ctx, tasks.NewBillingReconcile()); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		var status string
		if err := env.pool.QueryRow(ctx,
			"SELECT status::text FROM payments WHERE id = $1", sub.PaymentID).Scan(&status); err != nil {
			t.Fatalf("read payment: %v", err)
		}
		if status != "canceled" {
			t.Fatalf("платёж остался в статусе %q, ожидался canceled", status)
		}
		if b := getBilling(c, shop.ID); b.Plan != "free" {
			t.Fatalf("отменённый платёж поменял тариф на %s", b.Plan)
		}
	})

	t.Run("зависший платёж не блокирует продление навсегда", func(t *testing.T) {
		c := newClient(t)
		registerUser(c)
		shop := createShop(c)

		mustExec(t, "UPDATE shops SET plan = 'standard', paid_until = now() + interval '1 hour' WHERE id = $1", shop.ID)
		mustExec(t, `INSERT INTO subscriptions (shop_id, plan, status, period_start, period_end, payment_method_id)
			VALUES ($1, 'standard', 'active', now() - interval '29 days', now() + interval '1 hour', 'pm-stuck-1')`, shop.ID)
		// Платёж, зависший двое суток назад: ЮKassa о нём давно забыла.
		mustExec(t, `INSERT INTO payments (shop_id, plan, amount, currency, status, recurring, created_at)
			VALUES ($1, 'standard', 49000, 'RUB', 'pending', true, now() - interval '2 days')`, shop.ID)

		if err := env.processor.HandleBillingRenew(ctx, tasks.NewBillingRenew()); err != nil {
			t.Fatalf("renew: %v", err)
		}
		var fresh int
		if err := env.pool.QueryRow(ctx,
			`SELECT count(*) FROM payments WHERE shop_id = $1 AND created_at > now() - interval '1 minute'`,
			shop.ID).Scan(&fresh); err != nil {
			t.Fatalf("count payments: %v", err)
		}
		if fresh == 0 {
			t.Fatal("продление не состоялось: зависший платёж заблокировал списание")
		}
	})
}

func TestManualCheckoutResumesSameUpgrade(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 9, "pm-repeat-checkout")
	before := getBilling(c, shop.ID)
	path := "/api/v1/shops/" + shop.ID + "/billing/subscribe"
	body := map[string]string{"plan": "business", "period": "month"}

	type checkout struct {
		ID  string `json:"payment_id"`
		URL string `json:"confirmation_url"`
	}
	const requests = 4
	var results [requests]checkout
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.mustJSON("POST", path, body, http.StatusOK, &results[i])
		}()
	}
	wg.Wait()
	first := results[0]
	if first.ID == "" || first.URL == "" {
		t.Fatalf("missing checkout: %+v", first)
	}
	for _, repeat := range results[1:] {
		if repeat != first {
			t.Fatalf("duplicate checkout: %+v != %+v", repeat, first)
		}
	}
	if amount := ykAmount(t, first.ID); amount != "240.00" {
		t.Fatalf("upgrade price %s, want 240.00 RUB", amount)
	}

	// A dropped webhook does not allow paying a second time.
	env.yk.succeedByOurID(t, first.ID)
	var settled checkout
	c.mustJSON("POST", path, body, http.StatusOK, &settled)
	if settled.ID != first.ID || settled.URL != "" {
		t.Fatalf("settled checkout: %+v, want original id without redirect", settled)
	}
	after := getBilling(c, shop.ID)
	if after.Plan != "business" || !before.Subscription.PeriodEnd.Equal(after.Subscription.PeriodEnd) {
		t.Fatalf("invalid entitlement after upgrade: %+v", after)
	}
	if after.Subscription.AutoRenew || after.Subscription.CanResume {
		t.Fatalf("one-time upgrade retained an old payment method: %+v", after.Subscription)
	}
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/resume", nil, http.StatusConflict, nil)
	var payments int
	if err := env.pool.QueryRow(t.Context(), "SELECT count(*) FROM payments WHERE shop_id = $1", shop.ID).Scan(&payments); err != nil || payments != 1 {
		t.Fatalf("shop payments = %d, err %v, want 1", payments, err)
	}
}

func TestManualCheckoutRecoversAmbiguousProviderResponse(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	path := "/api/v1/shops/" + shop.ID
	body := map[string]string{"plan": "standard", "period": "year"}
	env.yk.mu.Lock()
	env.yk.dropNextResponse = true
	env.yk.mu.Unlock()
	c.mustJSON("POST", path+"/billing/subscribe", body, http.StatusBadGateway, nil)

	var originalID string
	if err := env.pool.QueryRow(t.Context(), "SELECT id FROM payments WHERE shop_id = $1 AND status = 'pending'", shop.ID).Scan(&originalID); err != nil {
		t.Fatalf("uncertain provider reply must leave a recoverable intent: %v", err)
	}
	// The provider must see byte-for-byte identical request data even when a
	// value used to construct the request changed since the first attempt.
	c.mustJSON("PATCH", path, map[string]string{"slug": uniqueSlug()}, http.StatusOK, nil)
	reusedID := subscribe(c, shop.ID, "standard", "year")
	if reusedID != originalID {
		t.Fatalf("new payment %s after ambiguous response, want same %s", reusedID, originalID)
	}
	if got := ykAmount(t, reusedID); got != "3510.00" {
		t.Fatalf("yearly payment amount: %s, want 3510.00", got)
	}
	payByOurID(c, reusedID)
	b := getBilling(c, shop.ID)
	if b.Plan != "standard" || b.Subscription == nil || b.Subscription.Period != "year" {
		t.Fatalf("annual payment did not activate annual subscription: %+v", b)
	}
}

func TestManualCheckoutReplacesExpiredProviderPayment(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	first := subscribe(c, shop.ID, "standard", "month")
	path := "/api/v1/shops/" + shop.ID + "/billing/subscribe"
	status, body := c.do("POST", path, map[string]string{"plan": "standard", "period": "year"})
	if status != http.StatusConflict || !strings.Contains(string(body), "payment_pending") {
		t.Fatalf("another selection before checkout ends: %d %s", status, body)
	}
	// No webhook from the provider. The new checkout should look up and
	// finalize the old checkout before opening another plan or period.
	env.yk.cancelByOurID(t, first)
	second := subscribe(c, shop.ID, "standard", "year")
	if second == first {
		t.Fatal("canceled checkout was reused")
	}
	if got := ykAmount(t, second); got != "3510.00" {
		t.Fatalf("replacement amount: %s, want 3510.00", got)
	}
}

func TestManualCheckoutAfterDefiniteProviderRejection(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	env.yk.mu.Lock()
	env.yk.rejectNextCreate = true
	env.yk.mu.Unlock()
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/subscribe", map[string]string{"plan": "standard"}, http.StatusBadGateway, nil)
	subscribe(c, shop.ID, "pro", "month")
}

func TestManualCheckoutStopsRetryAfterProviderKeyWindow(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	path := "/api/v1/shops/" + shop.ID + "/billing/subscribe"
	body := map[string]string{"plan": "standard", "period": "month"}
	env.yk.mu.Lock()
	env.yk.dropNextResponse = true
	env.yk.mu.Unlock()
	c.mustJSON("POST", path, body, http.StatusBadGateway, nil)
	mustExec(t, "UPDATE payments SET created_at = now() - interval '3 hours' WHERE shop_id = $1", shop.ID)
	if err := env.processor.HandleBillingReconcile(t.Context(), tasks.NewBillingReconcile()); err != nil {
		t.Fatalf("reconciliation: %v", err)
	}
	var originalID, originalStatus string
	if err := env.pool.QueryRow(t.Context(), "SELECT id, status FROM payments WHERE shop_id = $1", shop.ID).Scan(&originalID, &originalStatus); err != nil || originalStatus != "pending" {
		t.Fatalf("reconciliation closed recoverable checkout: status %q, err %v", originalStatus, err)
	}
	mustExec(t, "UPDATE payments SET created_at = now() - interval '23 hours 1 minute' WHERE id = $1", originalID)
	status, raw := c.do("POST", path, body)
	if status != http.StatusConflict || !strings.Contains(string(raw), "payment_pending") {
		t.Fatalf("old unknown checkout returned %d %s, want 409", status, raw)
	}
	mustExec(t, "UPDATE payments SET created_at = now() - interval '24 hours 1 minute' WHERE id = $1", originalID)
	newID := subscribe(c, shop.ID, "standard", "month")
	if newID == originalID {
		t.Fatal("expired provider key was reused")
	}
	if got := ykAmount(t, newID); got != "390.00" {
		t.Fatalf("fresh replacement amount: %s, want 390.00", got)
	}
}

func TestConcurrentRecurringRenewalForSamePeriod(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-parallel-renewal")
	ctx := t.Context()
	blocker, err := env.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(ctx) }()
	// A read-compatible lock lets both workers observe a due subscription
	// before either worker can reserve the charge.
	if _, err := blocker.Exec(ctx, "LOCK TABLE payments IN SHARE MODE"); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := env.processor.HandleBillingRenew(ctx, tasks.NewBillingRenew()); err != nil {
				t.Errorf("run renewal: %v", err)
			}
		}()
	}
	waitedForBoth := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var waiting int
		if err := env.pool.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting); err != nil {
			t.Error(err)
			break
		}
		if waiting == 2 {
			waitedForBoth = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Error(err)
	}
	wg.Wait()
	if !waitedForBoth {
		t.Fatal("failed to arrange two worker reservations concurrently")
	}
	var n int
	if err := env.pool.QueryRow(ctx, "SELECT count(*) FROM payments WHERE shop_id = $1 AND recurring AND provider_payment_id IS NOT NULL", shop.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("concurrent recurring jobs created %d provider charges, want one, err %v", n, err)
	}
}

func startAmbiguousRenewal(c *client, shopID string) (string, *payment.Payment) {
	c.t.Helper()
	env.yk.mu.Lock()
	env.yk.dropNextResponse = true
	env.yk.mu.Unlock()
	if err := env.processor.HandleBillingRenew(c.t.Context(), tasks.NewBillingRenew()); err != nil {
		c.t.Fatal(err)
	}
	var paymentID, status string
	if err := env.pool.QueryRow(c.t.Context(),
		"SELECT id, status FROM payments WHERE shop_id = $1 AND recurring", shopID,
	).Scan(&paymentID, &status); err != nil || status != "pending" {
		c.t.Fatalf("unknown renewal must remain pending, status %q, err %v", status, err)
	}
	env.yk.mu.Lock()
	providerID := env.yk.keys[paymentID]
	env.yk.mu.Unlock()
	remote := env.yk.get(c.t, providerID)
	if remote.Status != payment.StatusSucceeded {
		c.t.Fatalf("fake provider did not accept renewal: %s", remote.Status)
	}
	return paymentID, remote
}

func TestRenewalVerifiedWebhookRecoversUnboundPayment(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-ambiguous-renewal")
	before := getBilling(c, shop.ID).Subscription.PeriodEnd
	paymentID, remote := startAmbiguousRenewal(c, shop.ID)

	amount := remote.Amount
	env.yk.mu.Lock()
	remote.Amount.Value = "1.00"
	env.yk.mu.Unlock()
	postWebhook(c, ykNotification("payment.succeeded", remote), http.StatusNotFound)
	env.yk.mu.Lock()
	remote.Amount = amount
	remote.Metadata["shop_id"] = uniqueSlug()
	env.yk.mu.Unlock()
	postWebhook(c, ykNotification("payment.succeeded", remote), http.StatusNotFound)

	env.yk.mu.Lock()
	remote.Metadata["shop_id"] = shop.ID
	env.yk.mu.Unlock()
	// Предыдущая версия ошибочно закрывала попытку после 5xx.
	mustExec(t, "UPDATE payments SET status = 'canceled', checkout_request = NULL WHERE id = $1", paymentID)
	postWebhook(c, ykNotification("payment.succeeded", remote), http.StatusOK)
	postWebhook(c, ykNotification("payment.succeeded", remote), http.StatusOK)
	if after := getBilling(c, shop.ID).Subscription.PeriodEnd; !after.Equal(before.AddDate(0, 0, 30)) {
		t.Fatalf("verified paid renewal did not extend the subscription exactly once: %s -> %s", before, after)
	}
}

func TestRenewalReconcilesExactRequestWithoutWebhook(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-ambiguous-replay")
	before := getBilling(c, shop.ID).Subscription.PeriodEnd
	paymentID, remote := startAmbiguousRenewal(c, shop.ID)
	// Не пересобираем запрос с новым способом оплаты аккаунта.
	mustExec(t, "UPDATE subscriptions SET payment_method_id = 'pm-rotated' WHERE shop_id = $1", shop.ID)
	mustExec(t, "UPDATE payments SET created_at = now() - interval '1 hour' WHERE id = $1", paymentID)
	if err := env.processor.HandleBillingReconcile(t.Context(), tasks.NewBillingReconcile()); err != nil {
		t.Fatal(err)
	}
	var providerID, status string
	var retained bool
	if err := env.pool.QueryRow(t.Context(),
		"SELECT provider_payment_id, status, checkout_request IS NOT NULL FROM payments WHERE id = $1", paymentID,
	).Scan(&providerID, &status, &retained); err != nil || providerID != remote.ID || status != "succeeded" || retained {
		t.Fatalf("replay did not settle the original charge and clear request data: %q %q retained=%t err=%v", providerID, status, retained, err)
	}
	if after := getBilling(c, shop.ID).Subscription.PeriodEnd; !after.Equal(before.AddDate(0, 0, 30)) {
		t.Fatalf("subscription period after reconciliation: %s -> %s", before, after)
	}
}

func TestRenewalDoesNotReplayAfterProviderKeyWindow(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-ambiguous-old")
	paymentID, remote := startAmbiguousRenewal(c, shop.ID)
	mustExec(t, "UPDATE payments SET created_at = now() - interval '24 hours 3 minutes' WHERE id = $1", paymentID)
	if err := env.processor.HandleBillingReconcile(t.Context(), tasks.NewBillingReconcile()); err != nil {
		t.Fatal(err)
	}
	var status string
	var bound bool
	if err := env.pool.QueryRow(t.Context(),
		"SELECT status, provider_payment_id IS NOT NULL FROM payments WHERE id = $1", paymentID,
	).Scan(&status, &bound); err != nil || status != "pending" || bound {
		t.Fatalf("old unknown renewal was replayed or discarded: status %q bound=%t err=%v", status, bound, err)
	}
	postWebhook(c, ykNotification("payment.succeeded", remote), http.StatusOK)
}

func TestReconciliationMakesProgressPastPendingPaymentBatch(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	waiting := createShop(c)
	mustExec(t, `INSERT INTO payments (shop_id, plan, amount, provider_payment_id, created_at, updated_at)
		SELECT $1, 'pro', 89000, 'waiting-batch-' || n, now() - interval '2 days', now() - interval '2 days'
		FROM generate_series(1, 100) AS n`, waiting.ID)
	defer mustExec(t, "DELETE FROM payments WHERE shop_id = $1", waiting.ID)
	env.yk.mu.Lock()
	for n := 1; n <= 100; n++ {
		id := fmt.Sprintf("waiting-batch-%d", n)
		env.yk.payments[id] = &payment.Payment{ID: id, Status: payment.StatusPending}
	}
	env.yk.mu.Unlock()

	manual := createShop(c)
	manualPayment := subscribe(c, manual.ID, "pro", "month")
	env.yk.succeedByOurID(t, manualPayment)
	mustExec(t, "UPDATE payments SET created_at = now() - interval '1 hour' WHERE id = $1", manualPayment)

	renewed := paidShop(t, c, "pro", 1, "pm-review-limited-batch")
	before := getBilling(c, renewed.ID).Subscription.PeriodEnd
	paymentID, _ := startAmbiguousRenewal(c, renewed.ID)
	mustExec(t, "UPDATE payments SET created_at = now() - interval '22 hours' WHERE id = $1", paymentID)

	reconcile := func() {
		t.Helper()
		if err := env.processor.HandleBillingReconcile(t.Context(), tasks.NewBillingReconcile()); err != nil {
			t.Fatal(err)
		}
	}
	reconcile()
	if after := getBilling(c, renewed.ID).Subscription.PeriodEnd; !after.Equal(before.AddDate(0, 0, 30)) {
		t.Errorf("renewal with a limited replay window was stuck behind pending checkouts: %s -> %s", before, after)
	}
	reconcile()
	if plan := getBilling(c, manual.ID).Plan; plan != "pro" {
		t.Fatalf("pending checkouts blocked a confirmed purchase across consecutive scans: %s", plan)
	}
}

func TestCanceledRenewalDoesNotCreateFirstChargeDuringReconcile(t *testing.T) {
	for _, path := range []string{"cancel", "subscribe", "subscribe-after-period-end"} {
		t.Run(path, func(t *testing.T) {
			c := newClient(t)
			registerUser(c)
			shop := paidShop(t, c, "pro", 1, "pm-review-cancel")
			env.yk.mu.Lock()
			env.yk.failNextCreate = true
			env.yk.mu.Unlock()
			if err := env.processor.HandleBillingRenew(t.Context(), tasks.NewBillingRenew()); err != nil {
				t.Fatal(err)
			}
			var paymentID string
			if err := env.pool.QueryRow(t.Context(),
				"SELECT id FROM payments WHERE shop_id = $1 AND recurring AND status = 'pending' AND provider_payment_id IS NULL",
				shop.ID).Scan(&paymentID); err != nil {
				t.Fatal(err)
			}
			if path == "cancel" {
				c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/cancel", nil, http.StatusNoContent, nil)
			} else {
				if path == "subscribe-after-period-end" {
					// Окно между концом периода и запуском lifecycle.
					mustExec(t, "UPDATE subscriptions SET period_end = now() - interval '1 minute' WHERE shop_id = $1", shop.ID)
				}
				subscribe(c, shop.ID, "free", "month")
			}
			if getBilling(c, shop.ID).Subscription.AutoRenew {
				t.Fatal("cancellation did not disable renewal")
			}
			mustExec(t, "UPDATE payments SET created_at = now() - interval '1 hour' WHERE id = $1", paymentID)
			if err := env.processor.HandleBillingReconcile(t.Context(), tasks.NewBillingReconcile()); err != nil {
				t.Fatal(err)
			}
			env.yk.mu.Lock()
			providerID := env.yk.keys[paymentID]
			env.yk.mu.Unlock()
			if providerID != "" {
				t.Fatalf("reconciliation created a charge after cancellation: %s", providerID)
			}
			sub := getBilling(c, shop.ID).Subscription
			if sub.AutoRenew || sub.Status != "canceled" {
				t.Fatalf("reconciliation changed canceled subscription: %+v", sub)
			}
		})
	}
}

func TestLateRenewalCreditsPaidTimeWithoutOverridingCancellation(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-review-late-webhook")
	_, remote := startAmbiguousRenewal(c, shop.ID)
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/cancel", nil, http.StatusNoContent, nil)
	mustExec(t, "UPDATE subscriptions SET period_end = now() - interval '1 hour' WHERE shop_id = $1", shop.ID)
	mustExec(t, "UPDATE shops SET paid_until = now() - interval '1 hour' WHERE id = $1", shop.ID)
	if err := env.processor.HandleBillingLifecycle(t.Context(), tasks.NewBillingLifecycle()); err != nil {
		t.Fatal(err)
	}
	if sub := getBilling(c, shop.ID).Subscription; sub.Status != "expired" || sub.AutoRenew {
		t.Fatalf("subscription should be expired before the late webhook: %+v", sub)
	}
	postWebhook(c, ykNotification("payment.succeeded", remote), http.StatusOK)
	b := getBilling(c, shop.ID)
	if b.Plan != "pro" || time.Until(b.Subscription.PeriodEnd) < 29*24*time.Hour {
		t.Fatalf("confirmed renewal did not credit paid time: %+v", b.Subscription)
	}
	if b.Subscription.Status != "canceled" || b.Subscription.AutoRenew {
		t.Fatalf("late renewal should retain cancellation: %+v", b.Subscription)
	}
}

func TestCancellationClearsUnsentRenewalReservation(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-review-unsent")
	mustExec(t, `INSERT INTO payments (shop_id, plan, amount, recurring, checkout_request)
		VALUES ($1, 'pro', 89000, true, convert_to('{}', 'UTF8'))`, shop.ID)
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/billing/cancel", nil, http.StatusNoContent, nil)
	var status string
	if err := env.pool.QueryRow(t.Context(), "SELECT status FROM payments WHERE shop_id = $1 AND recurring",
		shop.ID).Scan(&status); err != nil || status != "canceled" {
		t.Fatalf("undispatched renewal still blocks the shop: status=%q err=%v", status, err)
	}
	payByOurID(c, subscribe(c, shop.ID, "pro", "year"))
}

func TestPendingCheckoutPreventsDeletionUntilSettled(t *testing.T) {
	for _, kind := range []string{"shop", "account"} {
		t.Run(kind, func(t *testing.T) {
			c := newClient(t)
			registerUser(c)
			shop := createShop(c)
			paymentID := subscribe(c, shop.ID, "pro", "month")
			path := "/api/v1/shops/" + shop.ID
			var request any
			if kind == "account" {
				path = "/api/v1/auth/me"
				request = map[string]string{"password": "password123"}
			}
			status, body := c.do("DELETE", path, request)
			if status != http.StatusConflict || !bytes.Contains(body, []byte(`"payment_pending"`)) {
				t.Fatalf("deletion should wait for an open payment: %d %s", status, body)
			}
			payByOurID(c, paymentID)
			if getBilling(c, shop.ID).Plan != "pro" {
				t.Fatal("payment could not settle after the guarded deletion")
			}
			c.mustJSON("DELETE", path, request, http.StatusNoContent, nil)
		})
	}
}

func TestPendingAnnualCheckoutBlocksMonthlyRenewal(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-review-manual-first")
	first := subscribe(c, shop.ID, "pro", "year")
	if err := env.processor.HandleBillingRenew(t.Context(), tasks.NewBillingRenew()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := env.pool.QueryRow(t.Context(), "SELECT count(*) FROM payments WHERE shop_id = $1 AND recurring",
		shop.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("pending annual checkout allowed %d automatic charges: %v", count, err)
	}
	payByOurID(c, first)
	if b := getBilling(c, shop.ID); b.Subscription.Period != "year" {
		t.Fatalf("annual checkout did not activate: %+v", b.Subscription)
	}
}

func TestCanceledAnnualCheckoutReleasesMonthlyRenewal(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-review-abandoned-annual")
	annual := subscribe(c, shop.ID, "pro", "year")
	env.yk.cancelByOurID(t, annual)
	mustExec(t, "UPDATE payments SET created_at = now() - interval '1 hour' WHERE id = $1", annual)
	if err := env.processor.HandleBillingReconcile(t.Context(), tasks.NewBillingReconcile()); err != nil {
		t.Fatal(err)
	}
	if err := env.processor.HandleBillingRenew(t.Context(), tasks.NewBillingRenew()); err != nil {
		t.Fatal(err)
	}
	var providerID string
	if err := env.pool.QueryRow(t.Context(), "SELECT provider_payment_id FROM payments WHERE shop_id = $1 AND recurring",
		shop.ID).Scan(&providerID); err != nil {
		t.Fatalf("canceled annual checkout blocked monthly renewal: %v", err)
	}
	postWebhook(c, ykNotification("payment.succeeded", env.yk.get(t, providerID)), http.StatusOK)
	if b := getBilling(c, shop.ID); b.Subscription.Period != "month" {
		t.Fatalf("monthly renewal did not activate: %+v", b.Subscription)
	}
}

func TestPendingMonthlyRenewalBlocksAnnualCheckout(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := paidShop(t, c, "pro", 1, "pm-review-renewal-first")
	_, remote := startAmbiguousRenewal(c, shop.ID)
	status, body := c.do("POST", "/api/v1/shops/"+shop.ID+"/billing/subscribe",
		map[string]string{"plan": "pro", "period": "year"})
	if status != http.StatusConflict || !bytes.Contains(body, []byte(`"payment_pending"`)) {
		t.Fatalf("pending renewal should block overlapping annual capture: %d %s", status, body)
	}
	postWebhook(c, ykNotification("payment.succeeded", remote), http.StatusOK)
	quote := getQuote(c, shop.ID, "pro", "year")
	if quote.Days < 30 {
		t.Fatalf("annual quote must include the paid month: %+v", quote)
	}
	annual := subscribe(c, shop.ID, "pro", "year")
	if amount := ykAmount(t, annual); amount != payment.FormatKopecks(quote.AmountRub*100) {
		t.Fatalf("annual checkout ignored renewed monthly value: %s, quote %+v", amount, quote)
	}
	payByOurID(c, annual)
}

func TestLegacyOverlappingPaymentsPreservePurchasedTime(t *testing.T) {
	for _, first := range []string{"monthly", "annual"} {
		t.Run(first, func(t *testing.T) {
			c := newClient(t)
			registerUser(c)
			shop := paidShop(t, c, "pro", 1, "pm-review-overlapping-legacy")
			annual := subscribe(c, shop.ID, "pro", "year")
			// Before the shared checkout guard a provider could hold both
			// payments in flight for the same shop.
			mustExec(t, "UPDATE payments SET status = 'canceled' WHERE id = $1", annual)
			if err := env.processor.HandleBillingRenew(t.Context(), tasks.NewBillingRenew()); err != nil {
				t.Fatal(err)
			}
			mustExec(t, "UPDATE payments SET status = 'pending' WHERE id = $1", annual)
			var providerID string
			if err := env.pool.QueryRow(t.Context(), "SELECT provider_payment_id FROM payments WHERE shop_id = $1 AND recurring",
				shop.ID).Scan(&providerID); err != nil {
				t.Fatal(err)
			}
			sendMonthly := func() {
				postWebhook(c, ykNotification("payment.succeeded", env.yk.get(t, providerID)), http.StatusOK)
			}
			if first == "monthly" {
				sendMonthly()
				payByOurID(c, annual)
			} else {
				payByOurID(c, annual)
				sendMonthly()
			}
			sub := getBilling(c, shop.ID).Subscription
			if sub.Period != "year" || time.Until(sub.PeriodEnd) < 394*24*time.Hour {
				t.Fatalf("expected annual plan with both periods credited: %+v", sub)
			}
			if sub.AutoRenew || sub.CanResume {
				t.Fatalf("older recurring payment must not reactivate renewal: %+v", sub)
			}
		})
	}
}
