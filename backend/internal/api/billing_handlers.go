package api

import (
	"net/http"
	"time"

	"katalog/backend/internal/application/billing"
	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/payment"
)

func (a *API) billingOptions() billing.Options {
	cfg := a.Cfg.Billing
	return billing.Options{
		Limits: func(plan string) billing.Limits {
			limits := cfg.Limits(plan)
			return billing.Limits{MaxPhotos: limits.MaxPhotos, MaxStorage: limits.MaxStorage}
		},
		Price: cfg.Price, Days: cfg.Days, SiteURL: a.Cfg.SiteURL,
		FirstStandardMonthShopID: cfg.FirstStandardMonthShopID,
		ReceiptVATCode:           cfg.ReceiptVATCode, ReturnURL: cfg.ReturnURL,
	}
}

func billingShop(row catalog.Shop) billing.Shop {
	return billing.Shop{
		ID: row.ID, OwnerID: row.OwnerID, Plan: row.Plan, BillingState: row.BillingState,
		StorageUsed: row.StorageUsed, PaidUntil: row.PaidUntil, TrialEndsAt: row.TrialEndsAt, AdminGranted: row.AdminGranted,
	}
}

type planInfo struct {
	ID           string `json:"id"`
	MaxPhotos    int64  `json:"max_photos"`
	MaxStorage   int64  `json:"max_storage"`
	PriceRub     int64  `json:"price_rub"`
	PriceYearRub int64  `json:"price_year_rub"`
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

type billingUsage struct {
	Photos      int64 `json:"photos"`
	StorageUsed int64 `json:"storage_used"`
	TrashPhotos int64 `json:"trash_photos"`
	TrashBytes  int64 `json:"trash_bytes"`
}

type billingResponse struct {
	Plan           string             `json:"plan"`
	BillingState   string             `json:"billing_state"`
	PaidUntil      *time.Time         `json:"paid_until"`
	TrialEndsAt    *time.Time         `json:"trial_ends_at"`
	TrialAvailable bool               `json:"trial_available"`
	AdminGranted   bool               `json:"admin_granted"`
	Usage          billingUsage       `json:"usage"`
	Limits         planInfo           `json:"limits"`
	Subscription   *subscriptionInfo  `json:"subscription"`
	Plans          []planInfo         `json:"plans"`
	FailedPayment  *failedPaymentInfo `json:"failed_payment"`
}

func (a *API) handleGetBilling(w http.ResponseWriter, r *http.Request) {
	summary, err := a.Billing.Get(r.Context(), billingShop(shopFromCtx(r)), a.billingOptions())
	if err != nil {
		a.writeProblem(w, "get billing", err)
		return
	}
	plans := make([]planInfo, 0, len(summary.Plans))
	for _, plan := range summary.Plans {
		plans = append(plans, planInfo(plan))
	}
	writeJSON(w, http.StatusOK, billingResponse{
		Plan: summary.Plan, BillingState: summary.BillingState, PaidUntil: summary.PaidUntil,
		TrialEndsAt: summary.TrialEndsAt, TrialAvailable: summary.TrialAvailable, AdminGranted: summary.AdminGranted,
		Usage: billingUsage(summary.Usage), Limits: planInfo(summary.Limits),
		Subscription: (*subscriptionInfo)(summary.Subscription), Plans: plans,
		FailedPayment: (*failedPaymentInfo)(summary.FailedPayment),
	})
}

type planQuote struct {
	Action    string    `json:"action"`
	Kind      string    `json:"kind,omitempty"`
	Plan      string    `json:"plan"`
	Period    string    `json:"period"`
	AmountRub int64     `json:"amount_rub"`
	Days      int       `json:"days"`
	PeriodEnd time.Time `json:"period_end"`
	FromPlan  string    `json:"from_plan,omitempty"`
}

func (a *API) handleQuoteBilling(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	choice := billing.PlanChoice{Plan: query.Get("plan"), Period: query.Get("period")}
	quote, err := a.Billing.Quote(r.Context(), billingShop(shopFromCtx(r)), choice, a.billingOptions())
	if err != nil {
		a.writeProblem(w, "quote billing", err)
		return
	}
	writeJSON(w, http.StatusOK, planQuote{
		Action: quote.Action, Kind: quote.Kind, Plan: quote.Plan, Period: quote.Period,
		AmountRub: quote.AmountKopecks / 100, Days: quote.Days, PeriodEnd: quote.PeriodEnd, FromPlan: quote.FromPlan,
	})
}

type subscribeRequest struct {
	Plan   string `json:"plan"`
	Period string `json:"period"`
}

type subscribeResponse struct {
	PaymentID       string `json:"payment_id,omitempty"`
	ConfirmationURL string `json:"confirmation_url,omitempty"`
	Scheduled       bool   `json:"scheduled"`
}

func (a *API) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	var req subscribeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Billing.Subscribe(r.Context(), billingShop(shopFromCtx(r)), billing.PlanChoice(req), a.billingOptions())
	if err != nil {
		a.writeProblem(w, "subscribe", err)
		return
	}
	writeJSON(w, http.StatusOK, subscribeResponse(result))
}

func (a *API) handleStartTrial(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	if err := a.Billing.StartTrial(r.Context(), shop.ID, shop.OwnerID); err != nil {
		a.writeProblem(w, "start trial", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleResumeSubscription(w http.ResponseWriter, r *http.Request) {
	if err := a.Billing.Resume(r.Context(), shopFromCtx(r).ID); err != nil {
		a.writeProblem(w, "resume subscription", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleCancelSubscription(w http.ResponseWriter, r *http.Request) {
	if err := a.Billing.Cancel(r.Context(), shopFromCtx(r).ID); err != nil {
		a.writeProblem(w, "cancel subscription", err)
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

func (a *API) handleListPayments(w http.ResponseWriter, r *http.Request) {
	rows, err := a.Billing.ListPayments(r.Context(), shopFromCtx(r).ID)
	if err != nil {
		a.writeProblem(w, "list payments", err)
		return
	}
	out := make([]paymentInfo, 0, len(rows))
	for _, pay := range rows {
		out = append(out, paymentInfo{
			ID: pay.ID.String(), CreatedAt: pay.CreatedAt, Plan: pay.Plan, FromPlan: pay.FromPlan,
			Kind: pay.Kind, Period: pay.Period, AmountRub: pay.Amount / 100, Status: pay.Status,
			Recurring: pay.Recurring, PeriodStart: pay.PeriodStart, PeriodEnd: pay.PeriodEnd,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": out})
}

type yooKassaNotification struct {
	Type   string          `json:"type"`
	Event  string          `json:"event"`
	Object payment.Payment `json:"object"`
}

func (a *API) handleYooKassaWebhook(w http.ResponseWriter, r *http.Request) {
	if err := a.Billing.CheckWebhookAvailability(); err != nil {
		a.writeProblem(w, "process yookassa webhook", err)
		return
	}
	var note yooKassaNotification
	if !decodeExternalJSON(w, r, &note) {
		return
	}
	if err := a.Billing.ProcessWebhook(r.Context(), note.Object.ID, a.billingOptions()); err != nil {
		a.writeProblem(w, "process yookassa webhook", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Ограничения Бесплатного тарифа (макет 18 · «Сравнение тарифов»):
// аналитика, водяной знак и пароли альбомов — только на платных. Проверка
// здесь, а не только в кабинете: иначе ограничение обходится одним запросом.
