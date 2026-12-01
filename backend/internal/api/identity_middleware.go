package api

import "net/http"

// requireVerifiedEmail guards creation of a shop.
func (a *API) requireVerifiedEmail(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := a.Identity.RequireVerifiedEmail(r.Context(), userID(r)); err != nil {
			a.writeProblem(w, "load user", err)
			return
		}
		next.ServeHTTP(w, r)
	})
}
