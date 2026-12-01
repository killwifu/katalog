package identity

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/notification"
)

const (
	tokenPurposeVerify = "everify"
	tokenPurposeReset  = "pwreset"
	verifyTokenTTL     = 24 * time.Hour
	resetTokenTTL      = time.Hour
	emailChangeTTL     = 24 * time.Hour
	resendInterval     = time.Minute
)

func (s *Service) send(ctx context.Context, to string, tpl notification.Template) {
	if to == "" {
		return
	}
	if err := s.Mail.Send(ctx, notification.Message{To: to, Subject: tpl.Subject, Text: tpl.Text, HTML: tpl.HTML}); err != nil {
		s.Log.Error("enqueue email failed", "to", to, "error", err)
	}
}

func (s *Service) sendVerificationEmail(ctx context.Context, user User, intent SignupIntent) {
	if user.Email == nil {
		return
	}
	token, err := s.Security.CreateToken(ctx, tokenPurposeVerify, user.ID, verifyTokenTTL)
	if err != nil {
		s.Log.Error("create verify token failed", "error", err)
		return
	}
	link := s.SiteURL + "/app/verify-email?token=" + token
	if query := intent.PlanQuery(); query != "" {
		link += "&" + query
	}
	s.send(ctx, *user.Email, notification.VerifyEmail(s.SiteURL, *user.Email, link))
}

func (s *Service) ResendVerification(ctx context.Context, userID uuid.UUID, intent SignupIntent) error {
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("load user: %w", err)
	}
	if user.EmailVerified || user.Email == nil {
		return nil
	}
	if !s.Security.AllowResend(ctx, "verify:"+user.ID.String(), resendInterval) {
		return resendSoon
	}
	s.sendVerificationEmail(ctx, user, intent)
	return nil
}

func (s *Service) ForgotPassword(ctx context.Context, rawEmail string) error {
	email := normalizeEmail(rawEmail)
	if email == "" {
		return invalidEmail
	}
	user, err := s.Repository.FindUserByEmail(ctx, email)
	if errors.Is(err, application.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load user for reset: %w", err)
	}
	if user.PasswordHash != nil && s.Security.AllowResend(ctx, "reset:"+email, resendInterval) {
		token, err := s.Security.CreateToken(ctx, tokenPurposeReset, user.ID, resetTokenTTL)
		if err != nil {
			return fmt.Errorf("create reset token: %w", err)
		}
		link := s.SiteURL + "/app/reset-password?token=" + token
		s.send(ctx, email, notification.ResetPassword(s.SiteURL, email, link))
	}
	return nil
}

func (s *Service) CheckResetToken(ctx context.Context, token string) error {
	ok, err := s.Security.TokenValid(ctx, tokenPurposeReset, token)
	if err != nil {
		return fmt.Errorf("check reset token: %w", err)
	}
	if !ok {
		return invalidToken
	}
	return nil
}

func (s *Service) consumeToken(ctx context.Context, purpose, token string) (uuid.UUID, error) {
	userID, err := s.Security.ConsumeToken(ctx, purpose, token)
	if errors.Is(err, ErrNoToken) {
		return uuid.Nil, invalidToken
	}
	return userID, err
}

func (s *Service) ResetPassword(ctx context.Context, token, password string) (*string, error) {
	if err := validNewPassword(password); err != nil {
		return nil, err
	}
	userID, err := s.consumeToken(ctx, tokenPurposeReset, token)
	if err != nil {
		return nil, fmt.Errorf("consume reset token: %w", err)
	}
	if err := s.updatePassword(ctx, userID, password, "reset"); err != nil {
		return nil, err
	}
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("load user: %w", err)
	}
	// Receiving the reset link also demonstrates ownership of the email.
	if !user.EmailVerified {
		if err := s.Repository.VerifyEmail(ctx, userID); err != nil {
			s.Log.Error("reset: set email verified failed", "user_id", userID, "error", err)
		}
	}
	if user.Email != nil {
		s.Security.ClearLoginLock(ctx, *user.Email)
	}
	return user.Email, nil
}

func (s *Service) VerifyEmail(ctx context.Context, token string) (Authenticated, error) {
	userID, err := s.consumeToken(ctx, tokenPurposeVerify, token)
	if err != nil {
		return Authenticated{}, fmt.Errorf("consume verify token: %w", err)
	}
	if err := s.Repository.VerifyEmail(ctx, userID); err != nil {
		return Authenticated{}, fmt.Errorf("set email verified: %w", err)
	}
	_ = s.Security.RevokeTokens(ctx, tokenPurposeVerify, userID)
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return Authenticated{}, fmt.Errorf("load user: %w", err)
	}
	session, err := s.createSession(ctx, user.ID)
	if err != nil {
		return Authenticated{}, err
	}
	return Authenticated{User: s.userDetails(ctx, user), Token: session}, nil
}

type EmailChange struct {
	UserID     uuid.UUID
	Email      string
	Credential string
}

// A password change or reset invalidates existing email-change links.
func emailChangeCredential(user User) string {
	hash := ""
	if user.PasswordHash != nil {
		hash = *user.PasswordHash
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(hash)))
}

type ChangeEmailInput struct {
	Email    string
	Password string
}

func (s *Service) ChangeEmail(ctx context.Context, userID uuid.UUID, input ChangeEmailInput) error {
	email, ok := parseNewEmail(input.Email)
	if !ok {
		return invalidEmail
	}
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("load user: %w", err)
	}
	if user.PasswordHash != nil {
		ok, err := s.Credentials.Verify(input.Password, *user.PasswordHash)
		if err != nil || !ok || utf8.RuneCountInString(input.Password) > maxAccountPassword {
			return &application.Problem{Kind: application.Invalid, Code: "wrong_password", Message: "current password is wrong"}
		}
	}
	if user.Email != nil && strings.EqualFold(*user.Email, email) {
		return &application.Problem{Kind: application.Invalid, Code: "same_email", Message: "this is the current email"}
	}
	if err := s.checkEmailAvailable(ctx, email); err != nil {
		return err
	}
	return s.sendEmailChange(ctx, user, email)
}

func (s *Service) sendEmailChange(ctx context.Context, user User, email string) error {
	if !s.Security.AllowResend(ctx, "emchg:"+user.ID.String(), resendInterval) {
		return resendSoon
	}
	token, err := s.Credentials.NewToken()
	if err != nil {
		return fmt.Errorf("generate token: %w", err)
	}
	change := EmailChange{UserID: user.ID, Email: email, Credential: emailChangeCredential(user)}
	if err := s.Security.StoreEmailChange(ctx, token, change, emailChangeTTL); err != nil {
		return fmt.Errorf("store email change: %w", err)
	}
	shopName := ""
	if shops, err := s.Repository.ListOwnerShops(ctx, user.ID); err == nil && len(shops) > 0 {
		shopName = shops[0].Name
	}
	link := s.SiteURL + "/app/confirm-email?token=" + token
	s.send(ctx, email, notification.ConfirmNewEmail(s.SiteURL, shopName, link))
	return nil
}

func (s *Service) ResendEmailChange(ctx context.Context, userID uuid.UUID) error {
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("load user: %w", err)
	}
	email, err := s.Security.PendingEmail(ctx, user.ID)
	if err != nil || email == "" {
		return &application.Problem{Kind: application.NotFound, Code: "not_found", Message: "no email change pending"}
	}
	return s.sendEmailChange(ctx, user, email)
}

func (s *Service) ConfirmEmailChange(ctx context.Context, token string) error {
	change, err := s.Security.ConsumeEmailChange(ctx, token)
	if errors.Is(err, application.ErrNotFound) || token == "" {
		return invalidToken
	}
	if err != nil {
		return fmt.Errorf("consume email change: %w", err)
	}
	user, err := s.Repository.FindUser(ctx, change.UserID)
	if errors.Is(err, application.ErrNotFound) || (err == nil && change.Credential != emailChangeCredential(user)) {
		return invalidToken
	}
	if err != nil {
		return fmt.Errorf("load email change user: %w", err)
	}
	// Recheck the password hash atomically when updating the email.
	updated, err := s.Repository.UpdateEmail(ctx, user.ID, change.Email, user.PasswordHash)
	if errors.Is(err, ErrEmailTaken) {
		return emailTaken
	}
	if err != nil {
		return fmt.Errorf("update email: %w", err)
	}
	if !updated {
		return invalidToken
	}
	if current, _ := s.Security.PendingEmail(ctx, user.ID); current == change.Email {
		_ = s.Security.ClearPendingEmail(ctx, user.ID)
	}
	return nil
}
