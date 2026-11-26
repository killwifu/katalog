package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type registrationReceipt struct {
	OfferAccepted    bool      `json:"offer_accepted"`
	MailingOptIn     bool      `json:"mailing_opt_in"`
	MailingDataOptIn bool      `json:"mailing_data_opt_in"`
	OfferVersion     string    `json:"offer_version"`
	MailingVersion   string    `json:"mailing_version"`
	ConfirmedAt      time.Time `json:"confirmed_at"`
	Source           string    `json:"source"`
	Email            string    `json:"email"`
}

func savedRegistration(t *testing.T, email string) registrationReceipt {
	t.Helper()
	var raw []byte
	err := env.pool.QueryRow(context.Background(), "SELECT registration_consents FROM users WHERE email = $1", email).Scan(&raw)
	if err != nil {
		t.Fatal(err)
	}
	var saved registrationReceipt
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.OfferAccepted || saved.OfferVersion == "" || saved.MailingVersion == "" || saved.ConfirmedAt.IsZero() || saved.Email != email {
		t.Fatalf("incomplete registration receipt: %+v", saved)
	}
	return saved
}

func TestRegistrationConsents(t *testing.T) {
	c := newClient(t)
	payload := map[string]any{"email": uniqueEmail(), "password": "password123"}
	for _, value := range []any{nil, false} {
		if value != nil {
			payload["offer_accepted"] = value
		}
		status, raw := c.do("POST", "/api/v1/auth/register", payload)
		if status != http.StatusBadRequest || !strings.Contains(string(raw), "offer_required") {
			t.Fatalf("register without acceptance: %d %s", status, raw)
		}
	}
	c.mustJSON("GET", "/api/v1/auth/me", nil, http.StatusUnauthorized, nil)

	payload["offer_accepted"] = true
	for _, flags := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		email := uniqueEmail()
		payload["email"] = email
		payload["mailing_opt_in"], payload["mailing_data_opt_in"] = flags[0], flags[1]
		var response map[string]any
		c.mustJSON("POST", "/api/v1/auth/register", payload, http.StatusCreated, &response)
		if _, leaked := response["registration_consents"]; leaked {
			t.Fatal("registration receipt exposed in API")
		}
		saved := savedRegistration(t, email)
		if saved.Source != "email" || saved.MailingOptIn != flags[0] || saved.MailingDataOptIn != flags[1] {
			t.Fatalf("unexpected registration receipt: %+v for flags %v", saved, flags)
		}
	}
}

func TestOAuthSignupFromLoginRequiresConsents(t *testing.T) {
	c := newClient(t)
	email := uniqueEmail()
	subject := fmt.Sprintf("new-oauth-%d", clientSeq.Add(1))
	c.mustJSON("POST", "/api/v1/auth/oauth/yandex/start", map[string]bool{"mailing_opt_in": true}, http.StatusBadRequest, nil)
	loc := oauthLogin(t, c, "yandex", "?trial=1&offer_accepted=true", subject, email)
	if loc != "/app/register?oauth_signup=1" {
		t.Fatalf("expected signup confirmation, got %q", loc)
	}
	c.mustJSON("GET", "/api/v1/auth/me", nil, http.StatusUnauthorized, nil)
	var exists bool
	if err := env.pool.QueryRow(context.Background(), "SELECT EXISTS (SELECT 1 FROM users WHERE email = $1)", email).Scan(&exists); err != nil || exists {
		t.Fatalf("account exists before consent: %v %v", exists, err)
	}

	choices := map[string]bool{"offer_accepted": true, "mailing_opt_in": true}
	newClient(t).mustJSON("POST", "/api/v1/auth/oauth/complete", choices, http.StatusBadRequest, nil)
	c.mustJSON("POST", "/api/v1/auth/oauth/complete", map[string]bool{"offer_accepted": false}, http.StatusBadRequest, nil)
	var result struct {
		RedirectURL string `json:"redirect_url"`
	}
	c.mustJSON("POST", "/api/v1/auth/oauth/complete", choices, http.StatusOK, &result)
	if result.RedirectURL != "/app/?trial=1" {
		t.Fatalf("unexpected signup redirect: %s", result.RedirectURL)
	}
	c.mustJSON("GET", "/api/v1/auth/me", nil, http.StatusOK, nil)
	c.mustJSON("POST", "/api/v1/auth/oauth/complete", choices, http.StatusBadRequest, nil)
	saved := savedRegistration(t, email)
	if saved.Source != "yandex" || !saved.MailingOptIn || saved.MailingDataOptIn {
		t.Fatalf("unexpected OAuth receipt: %+v", saved)
	}
}
