package integration

import (
	"net/http"
	"testing"
	"time"
)

func openPresentation(t *testing.T, c *client) {
	t.Helper()
	noFollow := *c.http
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noFollow.Get(env.srv.URL + "/api/v1/p/8e46f86b1c4e6a8995")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/app/register" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("redirect: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestPresentationPro(t *testing.T) {
	const key = "presentation:pro20:clicks"
	c := newClient(t)
	c.mustJSON("GET", "/api/v1/p/invalid", nil, 404, nil)
	registerUser(c)
	if b := getBilling(c, createShop(c).ID); b.Plan != "free" || !b.TrialAvailable {
		t.Fatalf("invalid offer: %+v", b)
	}
	before, err := env.rdb.IncrBy(t.Context(), key, 0).Result()
	if err != nil {
		t.Fatal(err)
	}
	c = newClient(t)
	openPresentation(t, c)
	openPresentation(t, c)
	if n, err := env.rdb.Get(t.Context(), key).Int64(); err != nil || n != before+2 {
		t.Fatalf("clicks %d -> %d, %v", before, n, err)
	}
	registerUser(c)
	checkPresentation(t, c)
}

func checkPresentation(t *testing.T, c *client) {
	t.Helper()
	b := getBilling(c, createShop(c).ID)
	if b.Plan != "pro" || b.TrialAvailable || b.TrialEndsAt == nil || b.PaidUntil == nil || *b.PaidUntil != *b.TrialEndsAt {
		t.Fatalf("first: %+v", b)
	}
	end, err := time.Parse(time.RFC3339, *b.TrialEndsAt)
	if err != nil || time.Until(end) < 480*time.Hour-time.Minute || time.Until(end) > 480*time.Hour+time.Minute {
		t.Fatalf("trial ends %v: %v", end, err)
	}
	if second := getBilling(c, createShop(c).ID); second.Plan != "free" || second.TrialAvailable {
		t.Fatalf("second: %+v", second)
	}
}

func TestPresentationOAuth(t *testing.T) {
	for _, provider := range []string{"yandex", "vk", "mailru"} {
		t.Run(provider, func(t *testing.T) {
			c := newClient(t)
			openPresentation(t, c)
			email := uniqueEmail()
			choices := map[string]any{"offer_accepted": true}
			if provider == "vk" {
				oauthLogin(t, c, provider, "", email, email)
				c.mustJSON("POST", "/api/v1/auth/oauth/complete", choices, http.StatusOK, nil)
			} else {
				oauthLogin(t, c, provider, "", email, email, choices)
			}
			checkPresentation(t, c)
		})
	}
	c := newClient(t)
	email := uniqueEmail()
	choices := map[string]any{"offer_accepted": true}
	oauthLogin(t, c, "yandex", "", email, email, choices)
	c = newClient(t)
	openPresentation(t, c)
	oauthLogin(t, c, "yandex", "", email, email, choices)
	if b := getBilling(c, createShop(c).ID); b.Plan != "free" || !b.TrialAvailable {
		t.Fatalf("existing user: %+v", b)
	}
}

func TestPresentationAdminStats(t *testing.T) {
	const path = "/api/v1/admin/overview"
	admin := newClient(t)
	admin.mustJSON("GET", path, nil, http.StatusUnauthorized, nil)
	u := registerUser(admin)
	admin.mustJSON("GET", path, nil, http.StatusNotFound, nil)
	makeAdmin(t, u.ID)
	type stats struct {
		Clicks        *int64 `json:"presentation_clicks"`
		Visitors      *int64 `json:"presentation_visitors"`
		Registrations *int64 `json:"presentation_registrations"`
	}
	read := func() stats {
		t.Helper()
		var s stats
		admin.mustJSON("GET", path, nil, http.StatusOK, &s)
		if s.Clicks == nil || s.Visitors == nil || s.Registrations == nil {
			t.Fatalf("missing stats: %+v", s)
		}
		return s
	}
	base := read()
	check := func(clicks, visitors, registrations int64) {
		t.Helper()
		s := read()
		dc, dv, dr := *s.Clicks-*base.Clicks, *s.Visitors-*base.Visitors, *s.Registrations-*base.Registrations
		if dc != clicks || dv != visitors || dr != registrations {
			t.Fatalf("got +%d clicks +%d visitors +%d registrations, want +%d +%d +%d", dc, dv, dr, clicks, visitors, registrations)
		}
	}
	c := newClient(t)
	c.mustJSON("GET", "/api/v1/p/invalid", nil, 404, nil)
	registerUser(newClient(t))
	check(0, 0, 0)
	openPresentation(t, c)
	openPresentation(t, c)
	var user userJSON
	c.mustJSON("POST", "/api/v1/auth/register", registrationPayload(uniqueEmail(), "password123"), http.StatusCreated, &user)
	check(2, 1, 0)
	mustExec(t, "UPDATE users SET email_verified_at=now() WHERE id=$1", user.ID)
	check(2, 1, 1)
	openPresentation(t, c)
	check(3, 1, 1)
	other := newClient(t)
	openPresentation(t, other)
	email := uniqueEmail()
	choices := map[string]any{"offer_accepted": true}
	oauthLogin(t, other, "yandex", "", email, email, choices)
	check(4, 2, 2)
	openPresentation(t, other)
	oauthLogin(t, other, "yandex", "", email, email, choices)
	check(5, 2, 2)
}
