package api

import (
	"net/http"

	"katalog/backend/internal/application/identity"
)

func (a *API) handleResendVerification(w http.ResponseWriter, r *http.Request) {
	var intent signupIntent
	if !decodeJSON(w, r, &intent) {
		return
	}
	err := a.Identity.ResendVerification(r.Context(), userID(r), identity.SignupIntent(intent))
	a.authNoContent(w, "resend verification", err)
}

type forgotPasswordRequest struct {
	Email string `json:"email"`
}

func (a *API) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req forgotPasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	a.authNoContent(w, "forgot password", a.Identity.ForgotPassword(r.Context(), req.Email))
}

type tokenRequest struct {
	Token string `json:"token"`
}

func (a *API) handleCheckResetToken(w http.ResponseWriter, r *http.Request) {
	var req tokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	a.authNoContent(w, "check reset token", a.Identity.CheckResetToken(r.Context(), req.Token))
}

type resetPasswordRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

func (a *API) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetPasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	email, err := a.Identity.ResetPassword(r.Context(), req.Token, req.Password)
	if err != nil {
		a.writeProblem(w, "reset password", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"email": email})
}

func (a *API) handleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	var req tokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := a.Identity.VerifyEmail(r.Context(), req.Token)
	if err != nil {
		a.writeProblem(w, "verify email", err)
		return
	}
	a.setSessionCookies(w, result.Token)
	writeJSON(w, http.StatusOK, toUserResponse(result.User))
}

func (a *API) handleCancelRegistration(w http.ResponseWriter, r *http.Request) {
	// Тело {} обязательно: JSON-тип запроса — защита от межсайтовой формы.
	var empty struct{}
	if !decodeJSON(w, r, &empty) {
		return
	}
	if err := a.Identity.CancelRegistration(r.Context(), userID(r)); err != nil {
		a.writeProblem(w, "cancel registration", err)
		return
	}
	a.clearSessionCookies(w)
	w.WriteHeader(http.StatusNoContent)
}

type changeEmailRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (a *API) handleChangeEmail(w http.ResponseWriter, r *http.Request) {
	var req changeEmailRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	err := a.Identity.ChangeEmail(r.Context(), userID(r), identity.ChangeEmailInput(req))
	a.authNoContent(w, "change email", err)
}

func (a *API) handleResendEmailChange(w http.ResponseWriter, r *http.Request) {
	a.authNoContent(w, "resend email change", a.Identity.ResendEmailChange(r.Context(), userID(r)))
}

func (a *API) handleConfirmEmailChange(w http.ResponseWriter, r *http.Request) {
	var req tokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	a.authNoContent(w, "confirm email change", a.Identity.ConfirmEmailChange(r.Context(), req.Token))
}
