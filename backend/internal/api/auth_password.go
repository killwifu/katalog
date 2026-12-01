package api

import "net/http"

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (a *API) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req changePasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	token, err := a.Identity.ChangePassword(r.Context(), userID(r), req.CurrentPassword, req.NewPassword)
	if err != nil {
		a.writeProblem(w, "change password", err)
		return
	}
	a.setSessionCookies(w, token)
	w.WriteHeader(http.StatusNoContent)
}
