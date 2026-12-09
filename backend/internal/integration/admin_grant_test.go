package integration

import (
	"context"
	"net/http"
	"testing"
	"time"

	"katalog/backend/internal/tasks"
)

func TestAdminSubscriptionGrant(t *testing.T) {
	seller := newClient(t)
	registerUser(seller)
	shop := createShop(seller)
	admin := newClient(t)
	makeAdmin(t, registerUser(admin).ID)

	grantPath := func(id string) string { return "/api/v1/admin/shops/" + id + "/billing/grants" }
	billingPath := "/api/v1/shops/" + shop.ID + "/billing"
	details := map[string]any{"plan": "pro", "duration_days": 30}
	seller.mustJSON("POST", grantPath(shop.ID), details, http.StatusNotFound, nil)
	admin.mustJSON("POST", grantPath("00000000-0000-0000-0000-000000000001"), details, http.StatusNotFound, nil)
	admin.mustJSON("POST", grantPath(shop.ID), map[string]any{"plan": "free", "duration_days": 30}, http.StatusBadRequest, nil)
	admin.mustJSON("POST", grantPath(shop.ID), map[string]any{"plan": "pro", "duration_days": 366}, http.StatusBadRequest, nil)
	admin.mustJSON("POST", grantPath(shop.ID), details, http.StatusNoContent, nil)
	var grant struct {
		Plan         string    `json:"plan"`
		PaidUntil    time.Time `json:"paid_until"`
		AdminGranted bool      `json:"admin_granted"`
		Subscription any       `json:"subscription"`
	}
	seller.mustJSON("GET", billingPath, nil, http.StatusOK, &grant)
	if grant.Plan != "pro" || !grant.AdminGranted || grant.Subscription != nil ||
		time.Until(grant.PaidUntil) < 30*24*time.Hour-time.Minute || time.Until(grant.PaidUntil) > 30*24*time.Hour {
		t.Fatalf("unexpected grant: %+v", grant)
	}
	seller.mustJSON("GET", "/api/v1/shops/"+shop.ID+"/stats?days=7", nil, http.StatusOK, nil)
	var payments int
	if err := env.pool.QueryRow(context.Background(), "SELECT count(*) FROM payments WHERE shop_id = $1", shop.ID).Scan(&payments); err != nil || payments != 0 {
		t.Fatalf("grant has %d payments, query error: %v", payments, err)
	}
	admin.mustJSON("POST", grantPath(shop.ID), details, http.StatusConflict, nil)
	var shops []struct {
		ID        string    `json:"id"`
		PaidUntil time.Time `json:"paid_until"`
	}
	admin.mustJSON("GET", "/api/v1/admin/shops?search="+shop.Slug, nil, http.StatusOK, &shops)
	if len(shops) != 1 || shops[0].ID != shop.ID || !shops[0].PaidUntil.Equal(grant.PaidUntil) {
		t.Fatalf("search result or grant date after retry: %+v", shops)
	}

	q := getQuote(seller, shop.ID, "pro", "month")
	if q.AmountRub != 890 || q.Kind != "period" {
		t.Fatalf("quote should use the full price: %+v", q)
	}
	mustExec(t, "UPDATE shops SET paid_until = now() - interval '1 minute' WHERE id = $1", shop.ID)
	if err := env.processor.HandleBillingLifecycle(context.Background(), tasks.NewBillingLifecycle()); err != nil {
		t.Fatal(err)
	}
	seller.mustJSON("GET", billingPath, nil, http.StatusOK, &grant)
	if grant.Plan != "free" || grant.AdminGranted {
		t.Fatalf("grant did not expire: %+v", grant)
	}

	seller.mustJSON("POST", billingPath+"/trial", nil, http.StatusNoContent, nil)
	admin.mustJSON("POST", grantPath(shop.ID), details, http.StatusConflict, nil)
	mustExec(t, "UPDATE shops SET paid_until = now() - interval '1 minute', trial_ends_at = now() - interval '1 minute' WHERE id = $1", shop.ID)
	paymentID := subscribe(seller, shop.ID, "pro", "month")
	admin.mustJSON("POST", grantPath(shop.ID), details, http.StatusConflict, nil)
	payByOurID(seller, paymentID)
	admin.mustJSON("POST", grantPath(shop.ID), details, http.StatusConflict, nil)
}

func TestPurchaseReplacesAdminGrant(t *testing.T) {
	seller := newClient(t)
	registerUser(seller)
	shop := createShop(seller)
	admin := newClient(t)
	makeAdmin(t, registerUser(admin).ID)
	admin.mustJSON("POST", "/api/v1/admin/shops/"+shop.ID+"/billing/grants",
		map[string]any{"plan": "business", "duration_days": 90}, http.StatusNoContent, nil)

	payByOurID(seller, subscribe(seller, shop.ID, "pro", "month"))
	var billing struct {
		Plan         string    `json:"plan"`
		PaidUntil    time.Time `json:"paid_until"`
		AdminGranted bool      `json:"admin_granted"`
		Subscription *struct {
			AutoRenew bool `json:"auto_renew"`
		} `json:"subscription"`
	}
	seller.mustJSON("GET", "/api/v1/shops/"+shop.ID+"/billing", nil, http.StatusOK, &billing)
	if billing.Plan != "pro" || billing.AdminGranted || billing.Subscription == nil || billing.Subscription.AutoRenew ||
		time.Until(billing.PaidUntil) < 30*24*time.Hour-time.Minute || time.Until(billing.PaidUntil) > 30*24*time.Hour {
		t.Fatalf("paid period must replace the grant: %+v", billing)
	}
}
