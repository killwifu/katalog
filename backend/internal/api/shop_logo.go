package api

import (
	"net/http"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/application/uploads"
)

func logoState(shop catalog.Shop) uploads.ShopLogo {
	return uploads.ShopLogo{ShopID: shop.ID, ShopSlug: shop.Slug, Active: shop.LogoID, Pending: shop.LogoUploadID}
}

// ponytail: оригинал, загруженный без confirm, лежит до удаления магазина —
// уборка зависших загрузок смотрит только на photos; добавить её для логотипов,
// если такие файлы начнут копиться.
func (a *API) handleLogoPresign(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Size int64 `json:"size"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Logos.Presign(r.Context(), shopFromCtx(r).ID, req.Size)
	if err != nil {
		a.writeProblem(w, "presign logo", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"logo_id": result.PhotoID.String(), "url": result.URL})
}

func (a *API) handleLogoConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LogoID string `json:"logo_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := a.Logos.Confirm(r.Context(), logoState(shopFromCtx(r)), req.LogoID); err != nil {
		a.writeProblem(w, "confirm logo", err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *API) handleLogoStatus(w http.ResponseWriter, r *http.Request) {
	shop := shopFromCtx(r)
	result, err := a.Logos.Status(r.Context(), logoState(shop), r.URL.Query().Get("logo_id"))
	if err != nil {
		a.writeProblem(w, "logo status", err)
		return
	}
	if result.State == "failed" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "failed", "reason": result.Reason})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": result.State, "logo_url": a.logoURL(shop)})
}

func (a *API) handleLogoDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.Logos.Delete(r.Context(), logoState(shopFromCtx(r))); err != nil {
		a.writeProblem(w, "delete logo", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
