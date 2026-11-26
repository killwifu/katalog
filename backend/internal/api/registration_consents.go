package api

import (
	"encoding/json"
	"net/http"
	"time"
)

// SHA-256 of the corresponding PDFs in frontend/storefront/public/legal-files.
const (
	registrationOfferVersion   = "d2b08988f68c1df41febeaed8789aed8aeb06f81e6fc22842dd1aafb515566e4"
	registrationMailingVersion = "f688904990a0dff2c725587ee09d4a2d66f30305e4629f1c3891b1f8baf9636a"
)

type registrationChoices struct {
	OfferAccepted    bool `json:"offer_accepted"`
	MailingOptIn     bool `json:"mailing_opt_in"`
	MailingDataOptIn bool `json:"mailing_data_opt_in"`
}

type registrationReceipt struct {
	registrationChoices
	OfferVersion   string    `json:"offer_version"`
	MailingVersion string    `json:"mailing_version"`
	ConfirmedAt    time.Time `json:"confirmed_at"`
	Source         string    `json:"source"`
	Email          string    `json:"email,omitempty"`
}

func (choices registrationChoices) validate(w http.ResponseWriter) bool {
	if !choices.OfferAccepted {
		apiError(w, http.StatusBadRequest, "offer_required", "offer acceptance is required")
		return false
	}
	return true
}

func (choices registrationChoices) receipt(source string) registrationReceipt {
	return registrationReceipt{
		registrationChoices: choices,
		OfferVersion:        registrationOfferVersion,
		MailingVersion:      registrationMailingVersion,
		ConfirmedAt:         time.Now().UTC(),
		Source:              source,
	}
}

func (receipt registrationReceipt) forEmail(email string) ([]byte, error) {
	receipt.Email = email
	return json.Marshal(receipt)
}
