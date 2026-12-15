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
	// A separate marker survives signup, without storing a browser identifier.
	const seenCookie = "vuad_pro20_seen"
	seen, err := r.Cookie(seenCookie)
	firstVisit := err != nil || seen.Value != "1"
	if err := a.Presentation.Record(r.Context(), firstVisit); err != nil {
		a.Log.Warn("count presentation click", "error", err)
	} else if firstVisit {
		http.SetCookie(w, &http.Cookie{Name: seenCookie, Value: "1", Path: "/api/v1/p/" + presentationCode, MaxAge: 365 * 86400, HttpOnly: true, Secure: a.Cfg.CookieSecure, SameSite: http.SameSiteLaxMode})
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
