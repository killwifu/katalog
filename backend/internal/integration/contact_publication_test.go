package integration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func contactApproval(c *client, slug string) map[string]any {
	c.t.Helper()
	var doc struct {
		Version string `json:"version"`
		Text    string `json:"text"`
	}
	c.mustJSON("GET", "/api/v1/public/legal/consent-public", nil, http.StatusOK, &doc)
	if doc.Version != fmt.Sprintf("%x", sha256.Sum256([]byte(doc.Text))) || !strings.Contains(doc.Text, "разрешённых для распространения") {
		c.t.Fatal("wrong consent text or version")
	}
	return map[string]any{
		"accepted": true, "full_name": "Иванова Анна", "document_version": doc.Version, "shop_url": "http://katalog.test/" + slug,
	}
}

func TestContactPublication(t *testing.T) {
	owner := newClient(t)
	user := registerUser(owner)
	shop := createShop(owner)
	privatePath := "/api/v1/shops/" + shop.ID
	publicPath := "/api/v1/public/shops/" + shop.Slug
	contacts := map[string]string{"telegram": "contact_owner"}
	owner.mustJSON("PATCH", privatePath, map[string]any{
		"contacts": contacts,
		"settings": map[string]string{"msg_template": "Напишите @contact_owner"},
	}, http.StatusOK, nil)

	var saved struct {
		Contacts map[string]string `json:"contacts"`
	}
	owner.mustJSON("GET", privatePath, nil, http.StatusOK, &saved)
	if saved.Contacts["telegram"] != contacts["telegram"] {
		t.Fatalf("owner lost saved contacts: %+v", saved)
	}

	buyer := newClient(t)
	assertContacts := func(path string, status int, want string) {
		t.Helper()
		code, raw := buyer.do("GET", path, nil)
		if code != status {
			t.Fatalf("GET %s: %d, want %d: %s", path, code, status, raw)
		}
		var page publicShopPage
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		wantHidden := want == "" && string(page.Shop.Contacts) != "{}"
		wantPublished := want != "" && !strings.Contains(string(page.Shop.Contacts), want)
		if wantHidden || wantPublished {
			t.Errorf("GET %s contacts: %s, want %q", path, page.Shop.Contacts, want)
		}
		if want == "" && strings.Contains(string(raw), "contact_owner") {
			t.Errorf("GET %s leaks a contact outside contacts: %s", path, raw)
		}
		for _, private := range []string{"Иванова Анна", *user.Email, owner.ip, "contact_publication", "not_a_channel"} {
			if strings.Contains(string(raw), private) {
				t.Errorf("GET %s leaks %q: %s", path, private, raw)
			}
		}
	}
	assertContacts(publicPath, http.StatusOK, "")
	album := createAlbum(owner, shop.ID)
	assertContacts(publicPath+"/albums/"+album.ID, http.StatusOK, "")
	mustExec(t, "UPDATE shops SET billing_state = 'suspended' WHERE id = $1", shop.ID)
	assertContacts(publicPath, http.StatusGone, "")
	mustExec(t, "UPDATE shops SET billing_state = 'ok' WHERE id = $1", shop.ID)

	approval := contactApproval(owner, shop.Slug)
	contacts["not_a_channel"] = "private_value"
	for _, bad := range []struct {
		name  string
		field string
		value string
		want  int
	}{
		{"stale document", "document_version", "old", http.StatusConflict},
		{"stale address", "shop_url", "https://katalog.test/another-address", http.StatusConflict},
		{"empty name", "full_name", " ", http.StatusBadRequest},
	} {
		t.Run(bad.name, func(t *testing.T) {
			original := approval[bad.field]
			approval[bad.field] = bad.value
			owner.mustJSON("PATCH", privatePath, map[string]any{
				"contacts": contacts, "contact_publication": approval,
			}, bad.want, nil)
			approval[bad.field] = original
		})
	}
	owner.mustJSON("PATCH", privatePath, map[string]any{
		"contacts": map[string]string{"not_a_channel": "private_value"}, "contact_publication": approval,
	}, http.StatusBadRequest, nil)
	assertContacts(publicPath, http.StatusOK, "")

	registerUser(buyer)
	buyer.mustJSON("PATCH", privatePath, map[string]any{
		"contacts": contacts, "contact_publication": approval,
	}, http.StatusNotFound, nil)
	grant := func(slug string) {
		t.Helper()
		approval["shop_url"] = "http://katalog.test/" + slug
		owner.mustJSON("PATCH", privatePath, map[string]any{
			"contacts": contacts, "contact_publication": approval,
		}, http.StatusOK, nil)
	}
	grant(shop.Slug)
	assertContacts(publicPath, http.StatusOK, "contact_owner")
	assertContacts(publicPath+"/albums/"+album.ID, http.StatusOK, "contact_owner")

	var receipt struct {
		FullName        string            `json:"full_name"`
		Email           string            `json:"email"`
		DocumentVersion string            `json:"document_version"`
		AcceptedAt      time.Time         `json:"accepted_at"`
		IP              string            `json:"ip"`
		ShopURL         string            `json:"shop_url"`
		Contacts        map[string]string `json:"contacts"`
		Restrictions    string            `json:"restrictions"`
	}
	var stored []byte
	if err := env.pool.QueryRow(context.Background(), "SELECT contact_publication FROM shops WHERE id=$1", shop.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(stored, &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.FullName != approval["full_name"] || receipt.Email != *user.Email || receipt.DocumentVersion != approval["document_version"] ||
		receipt.AcceptedAt.IsZero() || receipt.IP != owner.ip || receipt.ShopURL != "http://katalog.test/"+shop.Slug ||
		len(receipt.Contacts) != 1 || receipt.Contacts["telegram"] != contacts["telegram"] || receipt.Restrictions == "" {
		t.Fatalf("incomplete consent receipt: %+v", receipt)
	}

	owner.mustJSON("PATCH", privatePath, map[string]string{"description": "новое описание"}, http.StatusOK, nil)
	assertContacts(publicPath, http.StatusOK, "contact_owner")
	mustExec(t, "UPDATE shops SET billing_state = 'suspended' WHERE id = $1", shop.ID)
	assertContacts(publicPath, http.StatusGone, "contact_owner")
	owner.mustJSON("PATCH", privatePath, map[string]any{"contact_publication": map[string]bool{"accepted": false}}, http.StatusOK, nil)
	assertContacts(publicPath, http.StatusGone, "")
	mustExec(t, "UPDATE shops SET billing_state = 'ok' WHERE id = $1", shop.ID)

	grant(shop.Slug)
	contacts["telegram"] = "changed_contact"
	owner.mustJSON("PATCH", privatePath, map[string]any{"contacts": contacts}, http.StatusOK, nil)
	assertContacts(publicPath, http.StatusOK, "")
	grant(shop.Slug)
	assertContacts(publicPath, http.StatusOK, "changed_contact")
	newSlug := shop.Slug + "-new"
	owner.mustJSON("PATCH", privatePath, map[string]string{"slug": newSlug}, http.StatusOK, nil)
	assertContacts("/api/v1/public/shops/"+newSlug, http.StatusOK, "")
}
