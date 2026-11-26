package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"katalog/backend/internal/db"
)

type contactPublicationRequest struct {
	Accepted        *bool  `json:"accepted"`
	FullName        string `json:"full_name"`
	DocumentVersion string `json:"document_version"`
	ShopURL         string `json:"shop_url"`
}

type contactPublicationRecord struct {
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

type contactPublicationResponse struct {
	FullName        string `json:"full_name"`
	DocumentVersion string `json:"document_version"`
	Published       bool   `json:"published"`
	ShopURL         string `json:"shop_url"`
}

func (a *API) contactDocumentVersion() string {
	if a.Cfg.ContactConsentText == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(a.Cfg.ContactConsentText)))
}

func (a *API) handleContactConsentDocument(w http.ResponseWriter, _ *http.Request) {
	version := a.contactDocumentVersion()
	if version == "" {
		apiError(w, http.StatusNotFound, "not_found", "contact consent document is not available")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": version, "text": a.Cfg.ContactConsentText})
}

func (a *API) contactPublicationState(s db.Shop) contactPublicationResponse {
	var record contactPublicationRecord
	valid := json.Unmarshal(s.ContactPublication, &record) == nil
	version := a.contactDocumentVersion()
	shopURL := a.publicShopURL(s.Slug)
	return contactPublicationResponse{
		FullName:        record.FullName,
		DocumentVersion: version,
		Published:       valid && version != "" && record.DocumentVersion == version && record.RevokedAt == nil && record.ShopURL == shopURL,
		ShopURL:         shopURL,
	}
}

func (a *API) publicShopURL(slug string) string {
	return strings.TrimRight(a.Cfg.SiteURL, "/") + "/" + slug
}

func listedContacts(raw []byte) map[string]string {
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

func (a *API) publicShopContacts(s db.Shop) map[string]string {
	if !a.contactPublicationState(s).Published {
		return map[string]string{}
	}
	return listedContacts(s.Contacts)
}

func (a *API) prepareContactPublication(w http.ResponseWriter, r *http.Request, req updateShopRequest) (json.RawMessage, bool, bool) {
	publication := req.ContactPublication
	if publication == nil {
		return nil, false, true
	}
	if publication.Accepted == nil {
		apiError(w, http.StatusBadRequest, "invalid_contact_consent", "accepted must be specified")
		return nil, false, false
	}
	if !*publication.Accepted {
		return nil, true, true
	}
	version := a.contactDocumentVersion()
	if version == "" {
		apiError(w, http.StatusServiceUnavailable, "contact_consent_unavailable", "contact consent document is not available")
		return nil, false, false
	}
	if publication.DocumentVersion != version {
		apiError(w, http.StatusConflict, "contact_consent_changed", "read and accept the current consent document")
		return nil, false, false
	}
	shop := shopFromCtx(r)
	shopURL := a.publicShopURL(shop.Slug)
	if req.Slug != nil || publication.ShopURL != shopURL {
		apiError(w, http.StatusConflict, "contact_scope_changed", "read and accept the current storefront address")
		return nil, false, false
	}
	name := strings.Fields(publication.FullName)
	if len(name) < 2 || utf8.RuneCountInString(publication.FullName) > 200 || strings.ContainsFunc(publication.FullName, unicode.IsControl) ||
		!strings.ContainsFunc(name[0], unicode.IsLetter) || !strings.ContainsFunc(name[1], unicode.IsLetter) {
		apiError(w, http.StatusBadRequest, "invalid_contact_name", "enter a first name and last name")
		return nil, false, false
	}
	contacts := listedContacts(req.Contacts)
	if len(contacts) == 0 {
		apiError(w, http.StatusBadRequest, "contact_channel_required", "at least one supported contact channel must be supplied")
		return nil, false, false
	}
	ip, err := netip.ParseAddr(clientIP(r))
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_contact_consent", "could not record the client IP")
		return nil, false, false
	}
	user, err := a.Q.GetUserByID(r.Context(), userID(r))
	if err != nil {
		a.internalError(w, "load contact consent signer", err)
		return nil, false, false
	}
	if user.Email == nil || !user.EmailVerifiedAt.Valid {
		apiError(w, http.StatusForbidden, "email_not_verified", "a verified email is required to publish contacts")
		return nil, false, false
	}
	record, err := json.Marshal(contactPublicationRecord{
		FullName:        strings.Join(name, " "),
		Email:           *user.Email,
		DocumentVersion: version,
		AcceptedAt:      time.Now().UTC(),
		IP:              ip.String(),
		ShopURL:         shopURL,
		Contacts:        contacts,
		Restrictions:    "условия и запреты не установлены",
	})
	if err != nil {
		a.internalError(w, "encode contact consent", err)
		return nil, false, false
	}
	return record, false, true
}
