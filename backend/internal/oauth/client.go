// Package oauth implements the provider-specific OAuth HTTP protocol.
package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"katalog/backend/internal/application/identity"
	"katalog/backend/internal/config"
)

type Client struct {
	Providers map[string]config.OAuthProvider
	SiteURL   string
}

func (c Client) provider(name string) (config.OAuthProvider, bool) {
	p, ok := c.Providers[name]
	if !ok || p.ClientID == "" || (name == "yandex" && p.ClientSecret == "") {
		return config.OAuthProvider{}, false
	}
	return p, true
}

func (c Client) Available(name string) bool {
	_, ok := c.provider(name)
	return ok
}

func (c Client) redirectURI(provider string) string {
	return strings.TrimRight(c.SiteURL, "/") + "/api/v1/auth/oauth/" + provider + "/callback"
}

func (c Client) AuthorizationURL(name, state, verifier string) string {
	p, _ := c.provider(name)
	challenge := sha256.Sum256([]byte(verifier))
	v := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.ClientID},
		"redirect_uri":          {c.redirectURI(name)},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	if p.Scope != "" {
		v.Set("scope", p.Scope)
	}
	// Mail is an additional sign-in method of the VK ID app.
	if name == "mailru" {
		v.Set("provider", "mail_ru")
		v.Set("prompt", "login")
	}
	sep := "?"
	if strings.Contains(p.AuthURL, "?") {
		sep = "&"
	}
	return p.AuthURL + sep + v.Encode()
}

func (c Client) Exchange(ctx context.Context, exchange identity.OAuthExchange) (identity.OAuthProfile, error) {
	p, _ := c.provider(exchange.Provider)
	switch exchange.Provider {
	case "yandex":
		return yandexProfile(ctx, p, exchange.Code, exchange.Verifier)
	case "vk", "mailru":
		return vkProfile(ctx, p, exchange.Code, exchange.Verifier, exchange.DeviceID, exchange.State, c.redirectURI(exchange.Provider))
	}
	return identity.OAuthProfile{}, nil
}

var oauthHTTP = &http.Client{Timeout: 10 * time.Second}

// oauthJSON — запрос к провайдеру с разбором JSON-ответа.
func oauthJSON(req *http.Request, out any) error {
	resp, err := oauthHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", req.URL.Host, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func postForm(ctx context.Context, u string, v url.Values) *http.Request {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

// yandexProfile: https://yandex.ru/dev/id/doc/ru/codes/code-url и
// https://yandex.ru/dev/id/doc/ru/user-information. default_email — адрес
// Яндекс ID, подтверждённый Яндексом.
func yandexProfile(ctx context.Context, p config.OAuthProvider, code, verifier string) (identity.OAuthProfile, error) {
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := oauthJSON(postForm(ctx, p.TokenURL, url.Values{
		"grant_type": {"authorization_code"}, "code": {code},
		"client_id": {p.ClientID}, "client_secret": {p.ClientSecret}, "code_verifier": {verifier},
	}), &tok); err != nil {
		return identity.OAuthProfile{}, fmt.Errorf("token: %w", err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.UserInfoURL, nil)
	req.Header.Set("Authorization", "OAuth "+tok.AccessToken)
	var info struct {
		ID           string `json:"id"`
		DefaultEmail string `json:"default_email"`
		Login        string `json:"login"`
	}
	if err := oauthJSON(req, &info); err != nil {
		return identity.OAuthProfile{}, fmt.Errorf("userinfo: %w", err)
	}
	return identity.OAuthProfile{Subject: info.ID, Email: info.DefaultEmail, Label: info.Login}, nil
}

// vkProfile: VK ID OAuth 2.1 — обмен кода с code_verifier и device_id из
// колбэка, затем /oauth2/user_info. Почты может не быть (не дал доступ).
func vkProfile(ctx context.Context, p config.OAuthProvider, code, verifier, deviceID, state, redirectURI string) (identity.OAuthProfile, error) {
	var tok struct {
		AccessToken string `json:"access_token"`
		UserID      int64  `json:"user_id"`
		State       string `json:"state"`
	}
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {p.ClientID}, "device_id": {deviceID}, "redirect_uri": {redirectURI}, "state": {state},
	}
	if p.ClientSecret != "" {
		form.Set("service_token", p.ClientSecret)
	}
	if err := oauthJSON(postForm(ctx, p.TokenURL, form), &tok); err != nil {
		return identity.OAuthProfile{}, fmt.Errorf("token: %w", err)
	}
	if tok.State != state || tok.AccessToken == "" {
		return identity.OAuthProfile{}, fmt.Errorf("VK ID token response has invalid state or missing access token")
	}
	var info struct {
		User struct {
			// Строка или число — в документации VK ID встречается и то и другое.
			UserID    json.RawMessage `json:"user_id"`
			Email     string          `json:"email"`
			FirstName string          `json:"first_name"`
			LastName  string          `json:"last_name"`
		} `json:"user"`
	}
	if err := oauthJSON(postForm(ctx, p.UserInfoURL, url.Values{
		"client_id": {p.ClientID}, "access_token": {tok.AccessToken},
	}), &info); err != nil {
		return identity.OAuthProfile{}, fmt.Errorf("userinfo: %w", err)
	}
	sub := strings.Trim(string(info.User.UserID), `"`)
	if sub == "null" {
		sub = ""
	}
	if sub == "" && tok.UserID != 0 {
		sub = strconv.FormatInt(tok.UserID, 10)
	}
	label := strings.TrimSpace(info.User.FirstName + " " + info.User.LastName)
	return identity.OAuthProfile{Subject: sub, Email: info.User.Email, Label: label}, nil
}
