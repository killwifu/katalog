package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

const albumTokenHeader = "X-Album-Token"

func (a *API) handlePublicAlbumUnlock(w http.ResponseWriter, r *http.Request) {
	challenge, err := a.Storefront.PrepareUnlock(r.Context(), chi.URLParam(r, "slug"), chi.URLParam(r, "albumID"))
	if err != nil {
		a.writeStorefrontProblem(w, "prepare album unlock", err)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	pass, err := a.Storefront.Unlock(r.Context(), challenge, req.Password, clientIP(r))
	if err != nil {
		a.writeStorefrontProblem(w, "unlock public album", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": pass.Token, "expires_in": pass.ExpiresIn})
}
