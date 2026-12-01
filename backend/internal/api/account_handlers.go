package api

import "net/http"

type updateMeRequest struct {
	Phone *string `json:"phone"`
}

func (a *API) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	var req updateMeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	user, err := a.Identity.UpdateMe(r.Context(), userID(r), req.Phone)
	if err != nil {
		a.writeProblem(w, "update account", err)
		return
	}
	writeJSON(w, http.StatusOK, toUserResponse(user))
}

type deleteMeRequest struct {
	Password string `json:"password"`
}

func (a *API) handleDeleteMe(w http.ResponseWriter, r *http.Request) {
	var req deleteMeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := a.Identity.DeleteAccount(r.Context(), userID(r), req.Password); err != nil {
		a.writeProblem(w, "delete account", err)
		return
	}
	a.clearSessionCookies(w)
	w.WriteHeader(http.StatusNoContent)
}
