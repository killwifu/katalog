package storefront

import "katalog/backend/internal/contactpublication"

func (s *Service) contacts(shop Shop) map[string]string {
	state := contactpublication.ReadState(shop.ContactPublication,
		contactpublication.DocumentVersion(s.ConsentText), contactpublication.ShopURL(s.SiteURL, shop.Slug))
	if !state.Published {
		return map[string]string{}
	}
	return contactpublication.ListedContacts(shop.Contacts)
}
