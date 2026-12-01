package api

import (
	"net/http"
)

type contactPublicationRequest struct {
	Accepted        *bool  `json:"accepted"`
	FullName        string `json:"full_name"`
	DocumentVersion string `json:"document_version"`
	ShopURL         string `json:"shop_url"`
}

type contactPublicationResponse struct {
	FullName        string `json:"full_name"`
	DocumentVersion string `json:"document_version"`
	Published       bool   `json:"published"`
	ShopURL         string `json:"shop_url"`
}

func (a *API) handleContactConsentDocument(w http.ResponseWriter, _ *http.Request) {
	version, text, err := a.Shops.ConsentDocument()
	if err != nil {
		a.writeProblem(w, "load contact consent document", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": version, "text": text})
}
