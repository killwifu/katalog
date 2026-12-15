package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// handleAdminOverview — сводка платформы одним запросом.
func (a *API) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	row, err := a.Moderation.Overview(r.Context())
	if err != nil {
		a.internalError(w, "admin overview", err)
		return
	}
	var clicks, visitors *int64
	total, unique, err := a.Presentation.Counts(r.Context())
	if err != nil {
		a.Log.Warn("read presentation counts", "error", err)
	} else {
		clicks, visitors = &total, &unique
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"presentation_clicks":        clicks,
		"presentation_visitors":      visitors,
		"presentation_registrations": row.PresentationRegistrations,
		"active_shops":               row.ActiveShops,
		"suspended_shops":            row.SuspendedShops,
		"ready_photos":               row.ReadyPhotos,
		"open_complaints":            row.OpenComplaints,
		"storage_used":               row.StorageUsed,
	})
}

type adminShopResponse struct {
	ID           string     `json:"id"`
	Slug         string     `json:"slug"`
	Name         string     `json:"name"`
	Email        string     `json:"email"`
	Plan         string     `json:"plan"`
	Status       string     `json:"status"`
	BillingState string     `json:"billing_state"`
	StorageUsed  int64      `json:"storage_used"`
	Photos       int64      `json:"photos"`
	Complaints   int64      `json:"complaints"`
	PaidUntil    *time.Time `json:"paid_until"`
}

// handleAdminListShops — продавцы, сначала те, на кого больше жалоб:
// модератору важно отличить единичный случай от системы.
func (a *API) handleAdminListShops(w http.ResponseWriter, r *http.Request) {
	limit := int32(100)
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = int32(n)
		}
	}
	rows, err := a.Moderation.ListShops(r.Context(), limit, strings.TrimSpace(r.URL.Query().Get("search")))
	if err != nil {
		a.internalError(w, "admin list shops", err)
		return
	}
	out := make([]adminShopResponse, 0, len(rows))
	for _, s := range rows {
		item := adminShopResponse{
			ID:           s.ID.String(),
			Slug:         s.Slug,
			Name:         s.Name,
			Plan:         s.Plan,
			Status:       s.Status,
			BillingState: s.BillingState,
			StorageUsed:  s.StorageUsed,
			Photos:       s.Photos,
			Complaints:   s.Complaints,
			PaidUntil:    s.PaidUntil,
		}
		if s.Email != nil {
			item.Email = *s.Email
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleAdminGrantSubscription(w http.ResponseWriter, r *http.Request) {
	shopID, ok := moderationID(w, r, "shopID", "shop not found")
	if !ok {
		return
	}
	var req struct {
		Plan         string `json:"plan"`
		DurationDays int    `json:"duration_days"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	until, err := a.Billing.Grant(r.Context(), shopID, req.Plan, req.DurationDays)
	if err != nil {
		a.writeProblem(w, "grant subscription", err)
		return
	}
	a.Log.InfoContext(r.Context(), "admin granted subscription", "admin_id", userID(r), "shop_id", shopID, "plan", req.Plan, "paid_until", until)
	w.WriteHeader(http.StatusNoContent)
}
