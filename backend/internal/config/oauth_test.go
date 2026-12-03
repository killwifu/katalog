package config

import "testing"

func TestMailUsesVKIDWhenEnabled(t *testing.T) {
	t.Setenv("OAUTH_VK_CLIENT_ID", "vk-test-app")
	t.Setenv("OAUTH_VK_MAIL_ENABLED", "false")
	if _, ok := Load().OAuth["mailru"]; ok {
		t.Fatal("Mail login must be enabled explicitly for the VK ID app")
	}

	t.Setenv("OAUTH_VK_MAIL_ENABLED", "true")
	providers := Load().OAuth
	if mail := providers["mailru"]; mail != providers["vk"] || mail.ClientID != "vk-test-app" {
		t.Fatal("Mail must use the VK ID app and endpoints")
	}
}
