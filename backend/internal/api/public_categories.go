package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

type publicCategoryResponse struct {
	ParentSlug *string `json:"parent_slug"`
	Title      string  `json:"title"`
	Slug       string  `json:"slug"`
	AlbumCount int64   `json:"album_count"`
	OnHome     bool    `json:"on_home"`
}

func (a *API) handlePublicCategories(w http.ResponseWriter, r *http.Request) {
	categories, err := a.Storefront.ListCategories(r.Context(), chi.URLParam(r, "slug"))
	if err != nil {
		a.writeStorefrontProblem(w, "show public categories", err)
		return
	}
	out := make([]publicCategoryResponse, 0, len(categories))
	for _, category := range categories {
		out = append(out, publicCategoryResponse(category))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handlePublicCategory(w http.ResponseWriter, r *http.Request) {
	albums, err := a.Storefront.ListCategoryAlbums(r.Context(), chi.URLParam(r, "slug"), chi.URLParam(r, "categorySlug"))
	if err != nil {
		a.writeStorefrontProblem(w, "show public category", err)
		return
	}
	writeJSON(w, http.StatusOK, publicAlbumResponses(albums))
}
