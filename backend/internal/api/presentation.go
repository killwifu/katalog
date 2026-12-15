package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"katalog/backend/internal/application/identity"
)

const presentationCode = "8e46f86b1c4e6a8995"
const presentationCookie = "vuad_presentation"

func (a *API) handlePresentation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if chi.URLParam(r, "code") != presentationCode {
		apiError(w, http.StatusNotFound, "not_found", "unknown offer")
		return
	}
	if err := a.CountPresentationClick(r.Context()); err != nil {
		a.Log.Warn("count presentation click", "error", err)
	}
	a.setPresentationCookie(w, presentationCode, 86400)
	http.Redirect(w, r, "/app/register", http.StatusFound)
}

func (a *API) setPresentationCookie(w http.ResponseWriter, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: presentationCookie, Value: value, Path: "/api/v1/auth", MaxAge: seconds, HttpOnly: true, Secure: a.Cfg.CookieSecure, SameSite: http.SameSiteLaxMode})
}

func (i signupIntent) toDomain() identity.SignupIntent {
	return identity.SignupIntent{Plan: i.Plan, Period: i.Period, Trial: i.Trial}
}

func presentationEligible(r *http.Request) bool {
	c, err := r.Cookie(presentationCookie)
	return err == nil && c.Value == presentationCode
}
