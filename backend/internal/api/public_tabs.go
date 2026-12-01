package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"katalog/backend/internal/application/storefront"
)

type publicTabResponse struct {
	Title string `json:"title"`
	Slug  string `json:"slug"`
	Empty bool   `json:"empty,omitempty"`
}

type publicSectionResponse struct {
	Title  string                `json:"title"`
	Albums []publicAlbumResponse `json:"albums"`
}

func (a *API) handlePublicTab(w http.ResponseWriter, r *http.Request) {
	sections, err := a.Storefront.ListTab(r.Context(), chi.URLParam(r, "slug"), chi.URLParam(r, "tabSlug"))
	if err != nil {
		a.writeStorefrontProblem(w, "show public tab", err)
		return
	}
	writeJSON(w, http.StatusOK, publicSectionResponses(sections))
}

func publicSectionResponses(sections []storefront.SectionView) []publicSectionResponse {
	out := make([]publicSectionResponse, 0, len(sections))
	for _, section := range sections {
		out = append(out, publicSectionResponse{Title: section.Title, Albums: publicAlbumResponses(section.Albums)})
	}
	return out
}
