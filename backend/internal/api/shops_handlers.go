package api

import (
	"encoding/json"
	"net/http"
	"time"

	"katalog/backend/internal/application/catalog"
)

type shopResponse struct {
	ID           string          `json:"id"`
	Slug         string          `json:"slug"`
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	Contacts     json.RawMessage `json:"contacts"`
	Settings     json.RawMessage `json:"settings"`
	Status       string          `json:"status"`
	Plan         string          `json:"plan"`
	BillingState string          `json:"billing_state"`
	PaidUntil    *time.Time      `json:"paid_until"`
	StorageUsed  int64           `json:"storage_used"`
	StorageMax   int64           `json:"storage_max"`
	MaxPhotos    int64           `json:"max_photos"`
	// SlugChangeableAt — когда адрес можно будет сменить снова. null,
	// если можно прямо сейчас. Считает сервер: повторять правило
	// в кабинете значит разойтись с ним при первой правке срока.
	SlugChangeableAt *time.Time `json:"slug_changeable_at"`
	// LogoURL — логотип витрины; пусто — в шапке инициалы.
	LogoURL            string                     `json:"logo_url"`
	ContactPublication contactPublicationResponse `json:"contact_publication"`
}

func (a *API) toShopResponse(s catalog.Shop) shopResponse {
	limits := a.Cfg.Billing.Limits(s.Plan)
	resp := shopResponse{
		ID:                 s.ID.String(),
		Slug:               s.Slug,
		Name:               s.Name,
		Description:        s.Description,
		Contacts:           json.RawMessage(s.Contacts),
		Settings:           json.RawMessage(s.Settings),
		Status:             s.Status,
		Plan:               s.Plan,
		BillingState:       s.BillingState,
		StorageUsed:        s.StorageUsed,
		StorageMax:         limits.MaxStorage,
		MaxPhotos:          limits.MaxPhotos,
		SlugChangeableAt:   catalog.SlugChangeableAt(s.SlugChangedAt, time.Now()),
		LogoURL:            a.logoURL(s),
		ContactPublication: contactPublicationResponse(a.Shops.ContactState(s)),
		PaidUntil:          s.PaidUntil,
	}
	return resp
}

type createShopRequest struct {
	Slug        string          `json:"slug"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Contacts    json.RawMessage `json:"contacts"`
}

func (a *API) handleCreateShop(w http.ResponseWriter, r *http.Request) {
	var req createShopRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	shop, err := a.Shops.Create(r.Context(), userID(r), catalog.CreateShop(req))
	if err != nil {
		a.writeProblem(w, "create shop", err)
		return
	}
	writeJSON(w, http.StatusCreated, a.toShopResponse(shop))
}

func (a *API) handleListShops(w http.ResponseWriter, r *http.Request) {
	shops, err := a.Shops.List(r.Context(), userID(r))
	if err != nil {
		a.writeProblem(w, "list shops", err)
		return
	}
	out := make([]shopResponse, 0, len(shops))
	for _, shop := range shops {
		out = append(out, a.toShopResponse(shop))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleGetShop(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.toShopResponse(shopFromCtx(r)))
}

type updateShopRequest struct {
	Slug               *string                    `json:"slug"`
	Name               *string                    `json:"name"`
	Description        *string                    `json:"description"`
	Contacts           json.RawMessage            `json:"contacts"`
	Settings           json.RawMessage            `json:"settings"`
	ContactPublication *contactPublicationRequest `json:"contact_publication"`
}

func (a *API) handleUpdateShop(w http.ResponseWriter, r *http.Request) {
	var req updateShopRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	shop, err := a.Shops.Edit(r.Context(), userID(r), shopFromCtx(r), catalog.EditShop{
		Slug: req.Slug, Name: req.Name, Description: req.Description,
		Contacts: req.Contacts, Settings: req.Settings,
		ContactPublication: (*catalog.ContactConsent)(req.ContactPublication),
	}, clientIP(r))
	if err != nil {
		a.writeProblem(w, "update shop", err)
		return
	}
	writeJSON(w, http.StatusOK, a.toShopResponse(shop))
}

func (a *API) handleDeleteShop(w http.ResponseWriter, r *http.Request) {
	if err := a.Shops.Delete(r.Context(), shopRef(r), userID(r)); err != nil {
		a.writeProblem(w, "delete shop", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleSlugCheck(w http.ResponseWriter, r *http.Request) {
	code, err := a.Shops.CheckSlug(r.Context(), userID(r), r.URL.Query().Get("slug"))
	if err != nil {
		a.writeProblem(w, "check slug", err)
		return
	}
	if code != "" {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "error": code})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true})
}
