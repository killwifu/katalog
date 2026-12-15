package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"katalog/backend/internal/application/identity"
)

const (
	oauthStateCookie  = "katalog_oauth"
	oauthSignupCookie = "katalog_oauth_signup"
)

// handleAuthOptions — включённые провайдеры и месячные цены тарифов
// (для плашки выбранного тарифа на регистрации, когда магазина ещё нет).
func (a *API) handleAuthOptions(w http.ResponseWriter, _ *http.Request) {
	options := a.Identity.Options()
	writeJSON(w, http.StatusOK, map[string]any{"providers": options.Providers, "prices": options.Prices})
}

// OAuth authorization code + PKCE (S256). The browser cookie binds the
// callback to the browser that started the flow.
func (a *API) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "provider")
	if !a.Identity.OAuthAvailable(name) {
		apiError(w, http.StatusNotFound, "not_found", "provider is not configured")
		return
	}
	q := r.URL.Query()
	intent := identity.SignupIntent{Plan: q.Get("plan"), Period: q.Get("period"), Trial: q.Get("trial") == "1"}
	var choices *identity.RegistrationChoices
	var linkUser uuid.UUID
	if r.Method == http.MethodPost {
		var req struct {
			signupIntent
			registrationChoices
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		consents := identity.RegistrationChoices(req.registrationChoices)
		intent, choices = req.toDomain(), &consents
	} else if q.Get("link") == "1" {
		cookie, err := r.Cookie(sessionCookie)
		if err == nil {
			linkUser, err = a.Identity.Authenticate(r.Context(), cookie.Value)
		}
		if err != nil {
			http.Redirect(w, r, "/app/login?redirect=%2Fsettings", http.StatusFound)
			return
		}
	}

	intent.PresentationPro = presentationEligible(r)
	start, err := a.Identity.BeginOAuth(r.Context(), name, intent, choices, linkUser)
	if err != nil {
		a.writeProblem(w, "begin oauth", err)
		return
	}
	a.setOAuthStateCookie(w, start.State, int(identity.OAuthStateTTL.Seconds()))
	if r.Method == http.MethodPost {
		writeJSON(w, http.StatusOK, map[string]string{"redirect_url": start.URL})
		return
	}
	http.Redirect(w, r, start.URL, http.StatusFound)
}

func (a *API) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "provider")
	fail := func(err error) {
		if err != nil {
			a.Log.Warn("oauth login failed", "provider", name, "error", err)
		}
		http.Redirect(w, r, "/app/login?oauth_error=1", http.StatusFound)
	}
	if !a.Identity.OAuthAvailable(name) {
		fail(nil)
		return
	}
	input, ok := oauthCallbackInput(name, r.URL.Query())
	cookie, err := r.Cookie(oauthStateCookie)
	if !ok || input.State == "" || err != nil || cookie.Value != input.State {
		fail(nil)
		return
	}
	a.setOAuthStateCookie(w, "", -1)
	result, err := a.Identity.FinishOAuth(r.Context(), input)
	if result.Linking {
		switch {
		case err == nil:
			http.Redirect(w, r, "/app/settings?oauth_linked="+name+"#account", http.StatusFound)
		case errors.Is(err, identity.ErrIdentityTaken):
			http.Redirect(w, r, "/app/settings?oauth_error=taken#account", http.StatusFound)
		default:
			a.Log.Error("oauth link failed", "error", err)
			http.Redirect(w, r, "/app/settings?oauth_error=1#account", http.StatusFound)
		}
		return
	}
	var accountError *identity.OAuthAccountError
	switch {
	case errors.Is(err, identity.ErrOAuthCallbackExpired):
		fail(nil)
	case errors.As(err, &accountError):
		fail(err)
	case err != nil:
		a.writeProblem(w, "oauth callback", err)
	case result.SignupToken != "":
		a.setOAuthSignupCookie(w, result.SignupToken, int(identity.OAuthStateTTL.Seconds()))
		http.Redirect(w, r, "/app/register?oauth_signup=1", http.StatusFound)
	default:
		if result.Intent.PresentationPro {
			a.setPresentationCookie(w, "", -1)
		}
		a.setSessionCookies(w, result.Session)
		http.Redirect(w, r, oauthCabinetURL(result.Intent), http.StatusFound)
	}
}

// VK ID documents both flat callback parameters and a JSON payload for web.
func oauthCallbackInput(name string, q url.Values) (identity.OAuthCallbackInput, bool) {
	input := identity.OAuthCallbackInput{
		Provider: name, State: q.Get("state"), Code: q.Get("code"), DeviceID: q.Get("device_id"),
	}
	payload, present := q["payload"]
	if !present || (name != "vk" && name != "mailru") {
		return input, true
	}
	if len(payload) != 1 || q.Has("state") || q.Has("code") || q.Has("device_id") {
		return input, false
	}
	var data struct {
		Type     string `json:"type"`
		State    string `json:"state"`
		Code     string `json:"code"`
		DeviceID string `json:"device_id"`
	}
	if err := json.Unmarshal([]byte(payload[0]), &data); err != nil || data.Type != "code_v2" {
		return input, false
	}
	input.State, input.Code, input.DeviceID = data.State, data.Code, data.DeviceID
	return input, input.State != "" && input.Code != "" && input.DeviceID != ""
}

func oauthCabinetURL(intent identity.SignupIntent) string {
	if query := intent.PlanQuery(); query != "" {
		return "/app/?" + query
	}
	return "/app/"
}

func (a *API) setOAuthStateCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: oauthStateCookie, Value: token, Path: "/api/v1/auth/oauth",
		MaxAge: maxAge, HttpOnly: true, Secure: a.Cfg.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
}

func (a *API) setOAuthSignupCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: oauthSignupCookie, Value: token, Path: "/api/v1/auth/oauth/complete",
		MaxAge: maxAge, HttpOnly: true, Secure: a.Cfg.CookieSecure, SameSite: http.SameSiteStrictMode,
	})
}

func (a *API) handleOAuthComplete(w http.ResponseWriter, r *http.Request) {
	var choices registrationChoices
	if !decodeJSON(w, r, &choices) {
		return
	}
	var token string
	if cookie, err := r.Cookie(oauthSignupCookie); err == nil {
		token = cookie.Value
	}
	result, err := a.Identity.CompleteOAuthSignup(r.Context(), token, identity.RegistrationChoices(choices))
	if result.DiscardSignupToken {
		a.setOAuthSignupCookie(w, "", -1)
	}
	if err != nil {
		a.writeProblem(w, "complete oauth signup", err)
		return
	}
	if result.Intent.PresentationPro {
		a.setPresentationCookie(w, "", -1)
	}
	a.setSessionCookies(w, result.Session)
	writeJSON(w, http.StatusOK, map[string]string{"redirect_url": oauthCabinetURL(result.Intent)})
}
