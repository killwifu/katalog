package identity_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"katalog/backend/internal/application"
	"katalog/backend/internal/application/identity"
)

type loginSecurity struct {
	identity.Security
	fails int
}

func (s *loginSecurity) LoginLocked(context.Context, string) bool { return false }
func (s *loginSecurity) RecordLoginFailure(_ context.Context, email string, limit int64, ttl time.Duration) bool {
	if email != "test@example.com" || limit != 5 || ttl != 15*time.Minute {
		panic("unexpected login failure policy")
	}
	s.fails++
	return s.fails == int(limit)
}

func TestOverlongLoginPasswordsCountTowardLock(t *testing.T) {
	security := &loginSecurity{}
	service := identity.Service{Security: security}
	for i := 1; i <= 5; i++ {
		_, err := service.Login(context.Background(), identity.LoginInput{
			Email: "Test <TEST@example.com>", Password: strings.Repeat("ж", 129),
		})
		var problem *application.Problem
		want := "invalid_credentials"
		if i == 5 {
			want = "login_locked"
		}
		if !errors.As(err, &problem) || problem.Code != want {
			t.Fatalf("attempt %d gave %v; want %s", i, err, want)
		}
	}
}

type missingOAuthSignup struct {
	identity.Security
	consumed bool
}

func (s *missingOAuthSignup) ConsumeOAuthSignup(_ context.Context, token string) (identity.PendingOAuthSignup, bool, error) {
	s.consumed = token == "session"
	return identity.PendingOAuthSignup{}, false, application.ErrNotFound
}

func TestOAuthCompletionChecksConsentBeforeConsumingSignup(t *testing.T) {
	security := &missingOAuthSignup{}
	service := identity.Service{Security: security}
	for _, tc := range []struct {
		acceptOffer bool
		wantClear   bool
		wantCode    string
	}{
		{false, false, "offer_required"},
		{true, true, "oauth_signup_expired"},
	} {
		result, err := service.CompleteOAuthSignup(context.Background(), "session", identity.RegistrationChoices{
			OfferAccepted: tc.acceptOffer,
		})
		var problem *application.Problem
		if result.DiscardSignupToken != tc.wantClear || security.consumed != tc.acceptOffer ||
			!errors.As(err, &problem) || problem.Code != tc.wantCode {
			t.Fatalf("offer accepted %v gave result %+v, consumed %v and error %v",
				tc.acceptOffer, result, security.consumed, err)
		}
	}
}
