package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"katalog/backend/internal/application/storefront"
)

func (a *API) handlePublicPhoto(w http.ResponseWriter, r *http.Request) {
	result, err := a.Storefront.GetPhoto(r.Context(), storefront.PhotoInput{
		ShopSlug: chi.URLParam(r, "slug"), AlbumKey: chi.URLParam(r, "albumID"),
		PhotoKey: chi.URLParam(r, "photoID"), AlbumToken: r.Header.Get(albumTokenHeader),
	})
	if result.Private {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	if err != nil {
		a.writeStorefrontProblem(w, "show public photo", err)
		return
	}
	writeJSON(w, http.StatusOK, publicPhotoResponse(result.Photo))
}
