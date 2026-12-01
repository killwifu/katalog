package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"katalog/backend/internal/application/storefront"
)

type complaintRequest struct {
	URL           string `json:"url"`
	ReporterName  string `json:"reporter_name"`
	ReporterEmail string `json:"reporter_email"`
	Reason        string `json:"reason"`
}

func (a *API) handleCreateComplaint(w http.ResponseWriter, r *http.Request) {
	var req complaintRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	complaint, err := a.Storefront.CreateRightsComplaint(r.Context(), storefront.RightsComplaintInput(req))
	if err != nil {
		a.writeStorefrontProblem(w, "submit rights complaint", err)
		return
	}
	writeComplaint(w, complaint)
}

type buyerComplaintRequest struct {
	Target   string `json:"target"`
	TargetID string `json:"target_id"`
	Reason   string `json:"reason"`
	Comment  string `json:"comment"`
}

func (a *API) handleCreateBuyerComplaint(w http.ResponseWriter, r *http.Request) {
	shop, err := a.Storefront.PrepareBuyerComplaint(r.Context(), chi.URLParam(r, "slug"))
	if err != nil {
		a.writeStorefrontProblem(w, "load shop for buyer complaint", err)
		return
	}
	var req buyerComplaintRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	complaint, err := a.Storefront.CreateBuyerComplaint(r.Context(), shop, storefront.BuyerComplaintInput{
		Target: req.Target, TargetKey: req.TargetID, Reason: req.Reason, Comment: req.Comment,
		AlbumToken: r.Header.Get(albumTokenHeader),
	})
	if err != nil {
		a.writeStorefrontProblem(w, "submit buyer complaint", err)
		return
	}
	writeComplaint(w, complaint)
}

func writeComplaint(w http.ResponseWriter, complaint storefront.Complaint) {
	writeJSON(w, http.StatusCreated, map[string]string{"id": complaint.ID.String(), "status": complaint.Status})
}
