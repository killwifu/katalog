package oauth

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"katalog/backend/internal/config"
)

func TestVKProfileRejectsMismatchedTokenState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			t.Error("must reject the token before requesting the user profile")
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"test-token","user_id":42,"state":"different-state"}`)
	}))
	defer server.Close()

	_, err := vkProfile(t.Context(), config.OAuthProvider{
		ClientID: "test-client", TokenURL: server.URL + "/token", UserInfoURL: server.URL + "/info",
	}, "test-code", "test-verifier", "test-device", "expected-state", "https://example.test/callback")
	if err == nil {
		t.Fatal("accepted a token with a different state")
	}
}
