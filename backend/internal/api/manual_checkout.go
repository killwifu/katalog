package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"katalog/backend/internal/billing"
	"katalog/backend/internal/db"
	"katalog/backend/internal/mail"
)

var (
	errCheckoutPlanChanged  = errors.New("selected plan no longer requires payment")
	errCheckoutTrialActive  = errors.New("paid checkout is available after the trial")
	errReceiptEmailRequired = errors.New("a verified email is required for the receipt")
)

// reserveManualCheckout сериализует выбор незавершённой оплаты магазина.
// Запись с idempotence key и точным телом запроса существует до вызова ЮKassa.
func (a *API) reserveManualCheckout(ctx context.Context, shopID uuid.UUID, desiredPlan string, year bool) (db.Payment, error) {
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		return db.Payment{}, fmt.Errorf("begin checkout transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := a.Q.WithTx(tx)
	if err := q.LockShopBilling(ctx, shopID); err != nil {
		return db.Payment{}, fmt.Errorf("lock checkout: %w", err)
	}
	pay, err := getPendingCheckout(ctx, q, shopID)
	if err == nil {
		return pay, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return db.Payment{}, fmt.Errorf("find pending checkout: %w", err)
	}

	// Если расчёт по прошлому платежу только что завершился, читаем тариф и
	// период после проверки pending, прежде чем резервировать новый платёж.
	shop, err := q.GetShopByID(ctx, shopID)
	if err != nil {
		return db.Payment{}, fmt.Errorf("load current shop: %w", err)
	}
	sub, err := loadSubscription(ctx, q, shopID)
	if err != nil {
		return db.Payment{}, fmt.Errorf("load current subscription: %w", err)
	}
	quote, err := a.quotePlan(ctx, q, shop, sub, desiredPlan, year, time.Now())
	if err != nil {
		return db.Payment{}, fmt.Errorf("quote current plan: %w", err)
	}
	if quote.Action == "trial_active" {
		return db.Payment{}, errCheckoutTrialActive
	}
	if quote.Action != "pay" || (quote.Period == string(db.BillingPeriodYear)) != year {
		return db.Payment{}, errCheckoutPlanChanged
	}

	owner, err := q.GetUserByID(ctx, shop.OwnerID)
	if err != nil {
		return db.Payment{}, fmt.Errorf("load receipt customer: %w", err)
	}
	if owner.Email == nil || *owner.Email == "" || !owner.EmailVerifiedAt.Valid {
		return db.Payment{}, errReceiptEmailRequired
	}

	params := db.CreateManualPaymentParams{
		ID:     uuid.New(),
		ShopID: shopID,
		Plan:   db.ShopPlan(quote.Plan),
		Amount: quote.AmountKopecks,
		Period: db.BillingPeriod(quote.Period),
		Kind:   quote.Kind,
	}
	if quote.FromPlan != "" {
		params.FromPlan = db.NullShopPlan{ShopPlan: db.ShopPlan(quote.FromPlan), Valid: true}
	}
	if quote.Kind == "upgrade" {
		params.PeriodEnd = pgtype.Timestamptz{Time: quote.PeriodEnd, Valid: true}
	}
	params.CheckoutRequest, err = a.manualCheckoutRequest(params, shop.Slug, *owner.Email)
	if err != nil {
		return db.Payment{}, err
	}
	pay, err = q.CreateManualPayment(ctx, params)
	if err != nil {
		return db.Payment{}, fmt.Errorf("create checkout payment: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return db.Payment{}, fmt.Errorf("commit checkout: %w", err)
	}
	return pay, nil
}

func getPendingCheckout(ctx context.Context, q *db.Queries, shopID uuid.UUID) (db.Payment, error) {
	return q.GetPendingCheckout(ctx, db.GetPendingCheckoutParams{
		ShopID: shopID,
		UnboundCutoff: pgtype.Timestamptz{
			Time: time.Now().Add(-billing.ManualCheckoutAbandonAge), Valid: true,
		},
	})
}

// checkShopDeletion держит замок до удаления. Каскад не должен стереть
// платёж, который ещё может завершиться на стороне провайдера.
func (a *API) checkShopDeletion(w http.ResponseWriter, r *http.Request, q *db.Queries, shopID uuid.UUID) bool {
	ctx := r.Context()
	if err := q.LockShopBilling(ctx, shopID); err != nil {
		a.internalError(w, "lock billing before deletion", err)
		return false
	}
	if err := q.CancelUndispatchedRenewals(ctx, shopID); err != nil {
		a.internalError(w, "cancel undispatched renewals before deletion", err)
		return false
	}
	_, err := getPendingCheckout(ctx, q, shopID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return true
	case err == nil:
		apiError(w, http.StatusConflict, "payment_pending", "wait until the outstanding payment is complete")
	default:
		a.internalError(w, "check pending payment before deletion", err)
	}
	return false
}

func (a *API) manualCheckoutRequest(pay db.CreateManualPaymentParams, slug, email string) ([]byte, error) {
	returnURL, err := url.Parse(a.Cfg.Billing.ReturnURL)
	if err != nil {
		return nil, fmt.Errorf("parse payment return URL: %w", err)
	}
	query := returnURL.Query()
	query.Set("payment", pay.ID.String())
	returnURL.RawQuery = query.Encode()
	amount := billing.Amount{Value: billing.FormatKopecks(pay.Amount), Currency: "RUB"}
	plan := mail.PlanName(string(pay.Plan))
	period := periodLabel(string(pay.Period))
	itemName := fmt.Sprintf("Доступ к сервису ВУАД, тариф «%s» (%s)", plan, period)
	if pay.Kind == "upgrade" {
		itemName = fmt.Sprintf("Доплата за повышение тарифа ВУАД до «%s»", plan)
	}
	return json.Marshal(billing.CreatePaymentRequest{
		Amount:  amount,
		Capture: true,
		Receipt: &billing.Receipt{
			Customer: billing.ReceiptCustomer{Email: email},
			Internet: true,
			Items: []billing.ReceiptItem{{
				Description:    itemName,
				Amount:         amount,
				Quantity:       1,
				VATCode:        a.Cfg.Billing.ReceiptVATCode,
				PaymentMode:    "full_payment",
				PaymentSubject: "service",
				Measure:        "piece",
			}},
		},
		Confirmation: &billing.Confirmation{
			Type:      "redirect",
			ReturnURL: returnURL.String(),
		},
		Description: fmt.Sprintf("Тариф «%s» (%s) для %s", plan, period, slug),
		Metadata: map[string]string{
			"payment_id": pay.ID.String(),
			"shop_id":    pay.ShopID.String(),
			"period":     string(pay.Period),
		},
	})
}

func (a *API) handleManualCheckout(w http.ResponseWriter, r *http.Request, shopID uuid.UUID, plan, period string) {
	ctx := r.Context()
	year := period == string(db.BillingPeriodYear)
	for range 2 {
		pay, err := a.reserveManualCheckout(ctx, shopID, plan, year)
		switch {
		case errors.Is(err, errCheckoutPlanChanged):
			apiError(w, http.StatusConflict, "plan_is_current", "the selected plan no longer requires payment")
			return
		case errors.Is(err, errCheckoutTrialActive):
			writeTrialActive(w)
			return
		case errors.Is(err, errReceiptEmailRequired):
			apiError(w, http.StatusForbidden, "email_not_verified", "a verified email is required for the receipt")
			return
		case err != nil:
			a.internalError(w, "reserve manual checkout", err)
			return
		}
		if pay.Recurring {
			break
		}

		sameSelection := string(pay.Plan) == plan && string(pay.Period) == period
		var remote billing.Payment
		if pay.ProviderPaymentID != nil {
			remote, err = a.Billing.GetPayment(ctx, *pay.ProviderPaymentID)
		} else if sameSelection && len(pay.CheckoutRequest) > 0 && time.Since(pay.CreatedAt.Time) < billing.PaymentRetryWindow {
			remote, err = a.Billing.CreatePaymentJSON(ctx, pay.ID.String(), pay.CheckoutRequest)
			if billing.IsPaymentRejected(err) {
				if _, cancelErr := a.Q.CancelUnboundPayment(ctx, pay.ID); cancelErr != nil {
					a.Log.Error("cancel rejected checkout", "payment_id", pay.ID, "error", cancelErr)
				}
			}
			if err == nil && remote.ID == "" {
				err = errors.New("payment provider returned no payment id")
			}
			if err == nil {
				n, bindErr := a.Q.BindManualPaymentProvider(ctx, db.BindManualPaymentProviderParams{
					ID: pay.ID, ProviderPaymentID: &remote.ID,
				})
				if bindErr != nil {
					a.internalError(w, "save provider payment id", bindErr)
					return
				}
				if n == 0 {
					// A simultaneous retry may already have bound and
					// settled this same payment. A canceled unbound row
					// must never produce a payable URL.
					existing, lookupErr := a.Q.GetPaymentByProviderID(ctx, &remote.ID)
					if lookupErr != nil || existing.ID != pay.ID {
						break
					}
				}
			}
		} else {
			break
		}
		if err != nil {
			a.Log.Error("manual checkout provider request failed", "payment_id", pay.ID, "error", err)
			apiError(w, http.StatusBadGateway, "payment_provider_error", "payment provider is unavailable, try again later")
			return
		}

		switch remote.Status {
		case billing.StatusCanceled:
			if err := a.settlePaymentCanceled(ctx, remote); err != nil {
				a.internalError(w, "cancel expired checkout", err)
				return
			}
			if pay.ProviderPaymentID == nil {
				apiError(w, http.StatusBadGateway, "payment_provider_error", "payment provider canceled the checkout")
				return
			}
			continue
		case billing.StatusSucceeded:
			if err := a.settlePaymentSucceeded(ctx, remote); err != nil {
				a.internalError(w, "settle completed checkout", err)
				return
			}
			if !sameSelection {
				continue
			}
			writeJSON(w, http.StatusOK, subscribeResponse{PaymentID: pay.ID.String()})
			return
		case billing.StatusPending:
			if sameSelection && remote.Confirmation != nil && remote.Confirmation.ConfirmationURL != "" {
				writeJSON(w, http.StatusOK, subscribeResponse{
					PaymentID: pay.ID.String(), ConfirmationURL: remote.Confirmation.ConfirmationURL,
				})
				return
			}
		}
		break
	}
	apiError(w, http.StatusConflict, "payment_pending", "complete the pending payment or wait for it to expire")
}
