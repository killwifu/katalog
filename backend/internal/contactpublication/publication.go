// Package contactpublication defines the consent record and public contact policy.
package contactpublication

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type Record struct {
	FullName        string            `json:"full_name"`
	Email           string            `json:"email"`
	DocumentVersion string            `json:"document_version"`
	AcceptedAt      time.Time         `json:"accepted_at"`
	IP              string            `json:"ip"`
	ShopURL         string            `json:"shop_url"`
	Contacts        map[string]string `json:"contacts"`
	Restrictions    string            `json:"restrictions"`
	RevokedAt       *time.Time        `json:"revoked_at,omitempty"`
}

type State struct {
	FullName        string
	DocumentVersion string
	Published       bool
	ShopURL         string
}

func DocumentVersion(text string) string {
	if text == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
}

func ShopURL(siteURL, slug string) string {
	return strings.TrimRight(siteURL, "/") + "/" + slug
}

func ReadState(raw []byte, version, shopURL string) State {
	var record Record
	valid := json.Unmarshal(raw, &record) == nil
	return State{
		FullName:        record.FullName,
		DocumentVersion: version,
		Published:       valid && version != "" && record.DocumentVersion == version && record.RevokedAt == nil && record.ShopURL == shopURL,
		ShopURL:         shopURL,
	}
}

func ListedContacts(raw []byte) map[string]string {
	var stored map[string]string
	contacts := make(map[string]string)
	if json.Unmarshal(raw, &stored) != nil {
		return contacts
	}
	for _, channel := range []string{"telegram", "whatsapp", "vk", "max", "avito"} {
		if value := strings.TrimSpace(stored[channel]); value != "" {
			contacts[channel] = value
		}
	}
	return contacts
}
