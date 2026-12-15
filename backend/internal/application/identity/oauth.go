package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

const OAuthStateTTL = 10 * time.Minute

type OAuthState struct {
	Provider string               `json:"provider"`
	Verifier string               `json:"verifier"`
	Intent   SignupIntent         `json:"intent"`
	Consent  *RegistrationReceipt `json:"consent,omitempty"`
	// LinkUser indicates an existing account linking an additional sign-in.
	LinkUser uuid.UUID `json:"link_user,omitempty"`
}

type OAuthProfile struct {
	Subject string
	Email   string
	Label   string
}

type PendingOAuthSignup struct {
	Provider string
	Profile  OAuthProfile
	Intent   SignupIntent
}

type AuthOptions struct {
	Providers []string
	Prices    map[string]map[string]int64
}

func (s *Service) Options() AuthOptions {
	providers := []string{}
	for _, name := range []string{"yandex", "vk", "mailru"} {
		if s.OAuth.Available(name) {
			providers = append(providers, name)
		}
	}
	prices := map[string]map[string]int64{}
	for _, plan := range []string{"standard", "pro", "business"} {
		prices[plan] = map[string]int64{
			"month": s.RegistrationPrice(plan, false),
			"year":  s.RegistrationPrice(plan, true),
		}
	}
	return AuthOptions{Providers: providers, Prices: prices}
}

func (s *Service) OAuthAvailable(provider string) bool { return s.OAuth.Available(provider) }

type OAuthStart struct {
	State string
	URL   string
}

func (s *Service) BeginOAuth(ctx context.Context, provider string, intent SignupIntent, choices *RegistrationChoices, linkUser uuid.UUID) (OAuthStart, error) {
	state := OAuthState{Provider: provider, Intent: intent, LinkUser: linkUser}
	if choices != nil {
		if err := choices.validate(); err != nil {
			return OAuthStart{}, err
		}
		receipt := choices.receipt(provider, "")
		state.Consent = &receipt
	}
	token, err := s.Credentials.NewToken()
	if err != nil {
		return OAuthStart{}, fmt.Errorf("oauth state: %w", err)
	}
	state.Verifier, err = s.Credentials.NewToken()
	if err != nil {
		return OAuthStart{}, fmt.Errorf("oauth verifier: %w", err)
	}
	if err := s.Security.StoreOAuthState(ctx, token, state, OAuthStateTTL); err != nil {
		return OAuthStart{}, fmt.Errorf("store oauth state: %w", err)
	}
	return OAuthStart{State: token, URL: s.OAuth.AuthorizationURL(provider, token, state.Verifier)}, nil
}

var ErrOAuthCallbackExpired = errors.New("oauth callback expired or declined")

type OAuthCallbackInput struct {
	Provider string
	State    string
	Code     string
	DeviceID string
}

type OAuthExchange struct {
	OAuthCallbackInput
	Verifier string
}

type OAuthProvider interface {
	Available(provider string) bool
	AuthorizationURL(provider, state, verifier string) string
	Exchange(context.Context, OAuthExchange) (OAuthProfile, error)
}

type OAuthCallback struct {
	Intent      SignupIntent
	Linking     bool
	Session     string
	SignupToken string
}

// OAuthAccountError identifies a failure that sends the browser back to sign-in.
type OAuthAccountError struct{ Cause error }

func (e *OAuthAccountError) Error() string { return e.Cause.Error() }
func (e *OAuthAccountError) Unwrap() error { return e.Cause }

func (s *Service) FinishOAuth(ctx context.Context, input OAuthCallbackInput) (OAuthCallback, error) {
	state, err := s.Security.ConsumeOAuthState(ctx, input.State)
	if errors.Is(err, application.ErrNotFound) {
		return OAuthCallback{}, ErrOAuthCallbackExpired
	}
	if err != nil {
		return OAuthCallback{}, &OAuthAccountError{Cause: err}
	}
	// A provider decline lacks a code, and still consumes the matching state.
	if state.Provider != input.Provider || input.Code == "" {
		return OAuthCallback{}, ErrOAuthCallbackExpired
	}
	exchangeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	profile, err := s.OAuth.Exchange(exchangeCtx, OAuthExchange{OAuthCallbackInput: input, Verifier: state.Verifier})
	if err == nil && profile.Subject == "" {
		err = errors.New("empty subject")
	}
	if err != nil {
		return OAuthCallback{}, &OAuthAccountError{Cause: fmt.Errorf("provider exchange: %w", err)}
	}
	if state.LinkUser != uuid.Nil {
		return OAuthCallback{Linking: true}, s.linkOAuth(ctx, state.Provider, profile, state.LinkUser)
	}

	user, err := s.oauthUser(ctx, state.Provider, profile, state.Consent, state.Intent.PresentationPro)
	if errors.Is(err, errConsentNeeded) {
		token, err := s.Credentials.NewToken()
		if err != nil {
			return OAuthCallback{}, fmt.Errorf("oauth signup token: %w", err)
		}
		pending := PendingOAuthSignup{Provider: state.Provider, Profile: profile, Intent: state.Intent}
		if err := s.Security.StoreOAuthSignup(ctx, token, pending, OAuthStateTTL); err != nil {
			return OAuthCallback{}, fmt.Errorf("store oauth signup: %w", err)
		}
		return OAuthCallback{SignupToken: token}, nil
	}
	if err != nil {
		return OAuthCallback{}, &OAuthAccountError{Cause: fmt.Errorf("link user: %w", err)}
	}
	token, err := s.createSession(ctx, user.ID)
	return OAuthCallback{Session: token, Intent: state.Intent}, err
}

type OAuthCompletion struct {
	Intent             SignupIntent
	Session            string
	DiscardSignupToken bool
}

func (s *Service) CompleteOAuthSignup(ctx context.Context, token string, choices RegistrationChoices) (OAuthCompletion, error) {
	if err := choices.validate(); err != nil {
		return OAuthCompletion{}, err
	}
	expired := &application.Problem{Kind: application.Invalid, Code: "oauth_signup_expired", Message: "start OAuth sign-in again"}
	if token == "" {
		return OAuthCompletion{}, expired
	}
	pending, consumed, err := s.Security.ConsumeOAuthSignup(ctx, token)
	result := OAuthCompletion{DiscardSignupToken: consumed}
	if errors.Is(err, application.ErrNotFound) {
		result.DiscardSignupToken = true
		return result, expired
	}
	if err != nil {
		return result, fmt.Errorf("load oauth signup: %w", err)
	}
	receipt := choices.receipt(pending.Provider, "")
	user, err := s.oauthUser(ctx, pending.Provider, pending.Profile, &receipt, pending.Intent.PresentationPro)
	if err != nil {
		return result, fmt.Errorf("complete oauth signup: %w", err)
	}
	result.Intent = pending.Intent
	result.Session, err = s.createSession(ctx, user.ID)
	return result, err
}

// Mail sign-in returns the same VK ID subject as the VK sign-in route.
func oauthIdentityProvider(provider string) string {
	if provider == "mailru" {
		return "vk"
	}
	return provider
}

func (s *Service) linkOAuth(ctx context.Context, provider string, profile OAuthProfile, userID uuid.UUID) error {
	provider = oauthIdentityProvider(provider)
	uid, err := s.Repository.FindIdentity(ctx, provider, profile.Subject)
	switch {
	case err == nil && uid == userID:
		return nil
	case err == nil:
		return ErrIdentityTaken
	case !errors.Is(err, application.ErrNotFound):
		return fmt.Errorf("oauth link: get identity: %w", err)
	}
	if err := s.Repository.AddIdentity(ctx, provider, profile, userID); err != nil {
		return fmt.Errorf("oauth link: create identity: %w", err)
	}
	uid, err = s.Repository.FindIdentity(ctx, provider, profile.Subject)
	if err != nil {
		return fmt.Errorf("oauth link: verify identity owner: %w", err)
	}
	if uid != userID {
		return ErrIdentityTaken
	}
	return nil
}

func (s *Service) oauthUser(ctx context.Context, provider string, profile OAuthProfile, consent *RegistrationReceipt, presentationPro bool) (User, error) {
	provider = oauthIdentityProvider(provider)
	uid, err := s.Repository.FindIdentity(ctx, provider, profile.Subject)
	if err == nil {
		return s.Repository.FindUser(ctx, uid)
	}
	if !errors.Is(err, application.ErrNotFound) {
		return User{}, fmt.Errorf("get identity: %w", err)
	}

	var user User
	var verifyExisting bool
	err = s.Repository.WithOAuthSignup(ctx, func(tx OAuthSignup) error {
		email := normalizeEmail(profile.Email)
		var emailPtr *string
		if email != "" {
			emailPtr = &email
			var err error
			user, err = tx.FindOAuthUserByEmail(ctx, email)
			if err != nil && !errors.Is(err, application.ErrNotFound) {
				return fmt.Errorf("get user by email: %w", err)
			}
		}
		newUser := user.ID == uuid.Nil
		verifyExisting = !newUser && !user.EmailVerified
		if newUser || verifyExisting {
			if consent == nil || !consent.OfferAccepted {
				return errConsentNeeded
			}
			receipt := *consent
			receipt.Email = email
			var err error
			if newUser {
				user, err = tx.CreateOAuthUser(ctx, emailPtr, receipt, presentationPro)
				if err != nil {
					return fmt.Errorf("create user: %w", err)
				}
			} else {
				// Pre-verification credentials could belong to someone else.
				if err := tx.VerifyUserDropPassword(ctx, user.ID, receipt); err != nil {
					return fmt.Errorf("verify linked user: %w", err)
				}
				user, err = tx.FindUser(ctx, user.ID)
				if err != nil {
					return fmt.Errorf("get verified user: %w", err)
				}
			}
		}
		if err := tx.AddIdentity(ctx, provider, profile, user.ID); err != nil {
			return fmt.Errorf("create identity: %w", err)
		}
		linkedUser, err := tx.FindIdentity(ctx, provider, profile.Subject)
		if err != nil {
			return fmt.Errorf("get linked identity: %w", err)
		}
		if linkedUser != user.ID {
			return ErrIdentityTaken
		}
		return nil
	})
	if err != nil {
		return User{}, err
	}
	if verifyExisting {
		_ = s.Sessions.DeleteUserSessions(ctx, user.ID)
	}
	return user, nil
}
