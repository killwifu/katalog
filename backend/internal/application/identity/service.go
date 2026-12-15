package identity

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

var (
	invalidEmail = &application.Problem{Kind: application.Invalid, Code: "invalid_email", Message: "invalid email address"}
	emailTaken   = &application.Problem{Kind: application.Conflict, Code: "email_taken", Message: "email is already registered"}
	loginLocked  = &application.Problem{Kind: application.TooManyRequests, Code: "login_locked", Message: "too many failed attempts, try again in 15 minutes"}
	invalidLogin = &application.Problem{Kind: application.Unauthorized, Code: "invalid_credentials", Message: "wrong email or password"}
	invalidToken = &application.Problem{Kind: application.Invalid, Code: "invalid_token", Message: "token is invalid, expired or already used"}
	resendSoon   = &application.Problem{Kind: application.TooManyRequests, Code: "resend_too_soon", Message: "wait a minute before sending another email"}
)

type LoginInput struct {
	Email    string
	Password string
}

type RegisterInput struct {
	Email    string
	Password string
	Intent   SignupIntent
	Choices  RegistrationChoices
}

type Authenticated struct {
	User  UserView
	Token string
}

func (s *Service) Register(ctx context.Context, input RegisterInput) (Authenticated, error) {
	email, ok := parseNewEmail(input.Email)
	if !ok {
		return Authenticated{}, invalidEmail
	}
	if err := validNewPassword(input.Password); err != nil {
		return Authenticated{}, err
	}
	if err := input.Choices.validate(); err != nil {
		return Authenticated{}, err
	}
	if err := s.checkEmailAvailable(ctx, email); err != nil {
		return Authenticated{}, err
	}
	hash, err := s.Credentials.Hash(input.Password)
	if err != nil {
		return Authenticated{}, fmt.Errorf("hash password: %w", err)
	}
	user, err := s.Repository.CreateUser(ctx, email, hash, input.Choices.receipt("email", email), input.Intent.PresentationPro)
	if errors.Is(err, ErrEmailTaken) {
		return Authenticated{}, emailTaken
	}
	if err != nil {
		return Authenticated{}, fmt.Errorf("create user: %w", err)
	}
	token, err := s.createSession(ctx, user.ID)
	if err != nil {
		return Authenticated{}, err
	}
	// Первое письмо открывает интервал до «Отправить ещё раз».
	s.Security.AllowResend(ctx, "verify:"+user.ID.String(), resendInterval)
	s.sendVerificationEmail(ctx, user, input.Intent)
	return Authenticated{User: userView(user), Token: token}, nil
}

// Lock the mailbox for fifteen minutes after five failed attempts, across IPs.
const (
	loginMaxFails = 5
	loginLockTTL  = 15 * time.Minute
)

func (s *Service) Login(ctx context.Context, input LoginInput) (Authenticated, error) {
	email := normalizeEmail(input.Email)
	if s.Security.LoginLocked(ctx, email) {
		return Authenticated{}, loginLocked
	}
	fail := func() (Authenticated, error) {
		if s.Security.RecordLoginFailure(ctx, email, loginMaxFails, loginLockTTL) {
			return Authenticated{}, loginLocked
		}
		return Authenticated{}, invalidLogin
	}
	if utf8.RuneCountInString(input.Password) > maxAccountPassword {
		return fail()
	}
	user, err := s.Repository.FindUserByEmail(ctx, email)
	if errors.Is(err, application.ErrNotFound) {
		s.Credentials.VerifyDummy(input.Password)
		return fail()
	}
	if err != nil {
		return Authenticated{}, fmt.Errorf("load user: %w", err)
	}
	if user.PasswordHash == nil {
		return fail()
	}
	ok, err := s.Credentials.Verify(input.Password, *user.PasswordHash)
	if err != nil {
		return Authenticated{}, fmt.Errorf("verify password: %w", err)
	}
	if !ok {
		return fail()
	}
	s.Security.ClearLoginFailures(ctx, email)
	token, err := s.createSession(ctx, user.ID)
	if err != nil {
		return Authenticated{}, err
	}
	// Older verification links may have expired while the seller was signed out.
	if !user.EmailVerified && s.Security.AllowResend(ctx, "verify:"+user.ID.String(), resendInterval) {
		s.sendVerificationEmail(ctx, user, SignupIntent{})
	}
	return Authenticated{User: userView(user), Token: token}, nil
}

func (s *Service) createSession(ctx context.Context, userID uuid.UUID) (string, error) {
	token, err := s.Sessions.CreateSession(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return token, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (uuid.UUID, error) {
	uid, err := s.Sessions.FindSession(ctx, token)
	if errors.Is(err, ErrNoSession) {
		return uuid.Nil, &application.Problem{Kind: application.Unauthorized, Code: "unauthorized", Message: "session expired"}
	}
	return uid, err
}

func (s *Service) Logout(ctx context.Context, token string) {
	if err := s.Sessions.DeleteSession(ctx, token); err != nil {
		s.Log.Error("delete session failed", "error", err)
	}
}

func (s *Service) RequireAdmin(ctx context.Context, userID uuid.UUID) error {
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return err
	}
	if user.Role != "admin" {
		return &application.Problem{Kind: application.NotFound, Code: "not_found", Message: "not found"}
	}
	return nil
}

func (s *Service) RequireVerifiedEmail(ctx context.Context, userID uuid.UUID) error {
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return err
	}
	if !user.EmailVerified {
		return &application.Problem{Kind: application.Forbidden, Code: "email_not_verified", Message: "confirm your email first"}
	}
	return nil
}

func (s *Service) Me(ctx context.Context, userID uuid.UUID) (UserView, error) {
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return UserView{}, err
	}
	return s.userDetails(ctx, user), nil
}

func userView(user User) UserView {
	return UserView{
		ID: user.ID, Email: user.Email, Role: user.Role, EmailVerified: user.EmailVerified,
		HasPassword: user.PasswordHash != nil, Phone: user.Phone,
	}
}

func (s *Service) userDetails(ctx context.Context, user User) UserView {
	view := userView(user)
	if pending, err := s.Security.PendingEmail(ctx, user.ID); err == nil && pending != "" {
		view.PendingEmail = &pending
	}
	ids, err := s.Repository.ListIdentities(ctx, user.ID)
	if err != nil {
		s.Log.Warn("list identities", "user_id", user.ID, "error", err)
	}
	view.Identities = ids
	return view
}

func (s *Service) checkEmailAvailable(ctx context.Context, email string) error {
	_, err := s.Repository.FindUserByEmail(ctx, email)
	switch {
	case err == nil:
		return emailTaken
	case errors.Is(err, application.ErrNotFound):
		return nil
	default:
		return fmt.Errorf("check email uniqueness: %w", err)
	}
}

// Accept a parsed bare address and require a dotted domain for new addresses.
func parseNewEmail(raw string) (string, bool) {
	email := normalizeEmail(raw)
	_, domain, _ := strings.Cut(email, "@")
	if email == "" || !strings.Contains(domain, ".") || strings.HasSuffix(domain, ".") || strings.HasPrefix(domain, ".") {
		return "", false
	}
	return email, true
}

func normalizeEmail(raw string) string {
	addr, err := mail.ParseAddress(strings.ToLower(strings.TrimSpace(raw)))
	if err != nil {
		return ""
	}
	return strings.ToLower(addr.Address)
}

const maxAccountPassword = 128

func validNewPassword(password string) error {
	n := utf8.RuneCountInString(password)
	if n < 8 {
		return &application.Problem{Kind: application.Invalid, Code: "weak_password", Message: "password must be at least 8 characters"}
	}
	if n > maxAccountPassword {
		return &application.Problem{Kind: application.Invalid, Code: "password_too_long", Message: "password must be at most 128 characters"}
	}
	return nil
}
