package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/contactpublication"
)

type ContactConsent struct {
	Accepted        *bool
	FullName        string
	DocumentVersion string
	ShopURL         string
}

func contactScopeChanged() error {
	return conflict("contact_scope_changed", "read and accept the current storefront address")
}

func (s *Shops) prepareConsent(ctx context.Context, ownerID uuid.UUID, slug string, input EditShop, clientIP string) ([]byte, bool, error) {
	consent := input.ContactPublication
	if consent == nil {
		return nil, false, nil
	}
	if consent.Accepted == nil {
		return nil, false, invalid("invalid_contact_consent", "accepted must be specified")
	}
	if !*consent.Accepted {
		return nil, true, nil
	}
	version := contactpublication.DocumentVersion(s.ConsentText)
	if version == "" {
		return nil, false, &application.Problem{
			Kind: application.Unavailable, Code: "contact_consent_unavailable", Message: "contact consent document is not available",
		}
	}
	if consent.DocumentVersion != version {
		return nil, false, conflict("contact_consent_changed", "read and accept the current consent document")
	}
	shopURL := contactpublication.ShopURL(s.SiteURL, slug)
	if input.Slug != nil || consent.ShopURL != shopURL {
		return nil, false, contactScopeChanged()
	}
	name := strings.Fields(consent.FullName)
	if len(name) < 2 || utf8.RuneCountInString(consent.FullName) > 200 || strings.ContainsFunc(consent.FullName, unicode.IsControl) ||
		!strings.ContainsFunc(name[0], unicode.IsLetter) || !strings.ContainsFunc(name[1], unicode.IsLetter) {
		return nil, false, invalid("invalid_contact_name", "enter a first name and last name")
	}
	contacts := contactpublication.ListedContacts(input.Contacts)
	if len(contacts) == 0 {
		return nil, false, invalid("contact_channel_required", "at least one supported contact channel must be supplied")
	}
	ip, err := netip.ParseAddr(clientIP)
	if err != nil {
		return nil, false, invalid("invalid_contact_consent", "could not record the client IP")
	}
	email, err := s.Repository.GetVerifiedContactEmail(ctx, ownerID)
	if err != nil {
		return nil, false, fmt.Errorf("load contact consent signer: %w", err)
	}
	if email == nil {
		return nil, false, forbidden("email_not_verified", "a verified email is required to publish contacts")
	}
	raw, err := json.Marshal(contactpublication.Record{
		FullName: strings.Join(name, " "), Email: *email, DocumentVersion: version,
		AcceptedAt: time.Now().UTC(), IP: ip.String(), ShopURL: shopURL, Contacts: contacts,
		Restrictions: "условия и запреты не установлены",
	})
	if err != nil {
		return nil, false, fmt.Errorf("encode contact consent: %w", err)
	}
	return raw, false, nil
}
