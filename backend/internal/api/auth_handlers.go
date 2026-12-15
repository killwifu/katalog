package api

import (
	"net/http"

	"katalog/backend/internal/application/identity"
)

const (
	sessionCookie = "katalog_session"
	// signedHintCookie — подсказка «сессия есть» для публичных страниц.
	// Сама сессия httpOnly и из JS не читается, а статическая главная
	// не может знать о ней на сервере: она отдаётся из кеша всем одинаково.
	// Поэтому рядом кладём булев маркер, доступный скрипту.
	//
	// Секретов в нём нет и авторизацией он не является: доступ по-прежнему
	// проверяется по httpOnly-сессии на сервере. Маркер лишь решает,
	// написать в шапке «Кабинет» или «Войти».
	signedHintCookie = "katalog_signed"
)

type credentialsRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type registerRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	signupIntent
	registrationChoices
}

type userResponse struct {
	ID            string  `json:"id"`
	Email         *string `json:"email"`
	Role          string  `json:"role"`
	EmailVerified bool    `json:"email_verified"`
	// PendingEmail — новая почта из «Настроек», ждущая подтверждения по ссылке.
	PendingEmail *string `json:"pending_email"`
	// HasPassword — false у аккаунта, созданного входом через Яндекс/VK:
	// смена почты и пароля у него не спрашивает текущий пароль.
	HasPassword bool `json:"has_password"`
	// Phone — для связи по вопросам аккаунта (Настройки · «Личные данные»).
	Phone *string `json:"phone"`
	// Identities — подключённые входы через соцсети (Настройки).
	Identities []identityResponse `json:"identities,omitempty"`
}

type identityResponse struct {
	Provider string  `json:"provider"`
	Label    *string `json:"label"`
}

func toUserResponse(u identity.UserView) userResponse {
	resp := userResponse{
		ID: u.ID.String(), Email: u.Email, Role: u.Role, EmailVerified: u.EmailVerified,
		PendingEmail: u.PendingEmail, HasPassword: u.HasPassword, Phone: u.Phone,
	}
	for _, id := range u.Identities {
		resp.Identities = append(resp.Identities, identityResponse{Provider: id.Provider, Label: id.Label})
	}
	return resp
}

func (a *API) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	intent := req.toDomain()
	intent.PresentationPro = presentationEligible(r)
	result, err := a.Identity.Register(r.Context(), identity.RegisterInput{
		Email: req.Email, Password: req.Password,
		Intent: intent, Choices: identity.RegistrationChoices(req.registrationChoices),
	})
	if err != nil {
		a.writeProblem(w, "register", err)
		return
	}
	if intent.PresentationPro {
		a.setPresentationCookie(w, "", -1)
	}
	a.setSessionCookies(w, result.Token)
	writeJSON(w, http.StatusCreated, toUserResponse(result.User))
}

func (a *API) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req credentialsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Identity.Login(r.Context(), identity.LoginInput(req))
	if err != nil {
		a.writeProblem(w, "login", err)
		return
	}
	a.setSessionCookies(w, result.Token)
	writeJSON(w, http.StatusOK, toUserResponse(result.User))
}

func (a *API) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		a.Identity.Logout(r.Context(), cookie.Value)
	}
	a.clearSessionCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleMe(w http.ResponseWriter, r *http.Request) {
	user, err := a.Identity.Me(r.Context(), userID(r))
	if err != nil {
		a.writeProblem(w, "load current user", err)
		return
	}
	writeJSON(w, http.StatusOK, toUserResponse(user))
}

func (a *API) setSessionCookies(w http.ResponseWriter, token string) {
	maxAge := int(a.Cfg.SessionTTL.Seconds())
	http.SetCookie(w, a.sessionCookie(token, maxAge))
	http.SetCookie(w, a.signedHintCookie("1", maxAge))
}

func (a *API) clearSessionCookies(w http.ResponseWriter) {
	http.SetCookie(w, a.sessionCookie("", -1))
	http.SetCookie(w, a.signedHintCookie("", -1))
}

func (a *API) sessionCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   a.Cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
}

// signedHintCookie — маркер для публичных страниц: httpOnly у него нет
// намеренно, иначе скрипт шапки его не прочитает. Значение — просто "1".
func (a *API) signedHintCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     signedHintCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: false,
		Secure:   a.Cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
}

func (a *API) internalError(w http.ResponseWriter, op string, err error) {
	a.Log.Error(op+" failed", "error", err)
	apiError(w, http.StatusInternalServerError, "internal", "internal error")
}

func (a *API) authNoContent(w http.ResponseWriter, op string, err error) {
	if err != nil {
		a.writeProblem(w, op, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
