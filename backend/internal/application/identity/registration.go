package identity

import (
	"net/url"
	"time"

	"katalog/backend/internal/application"
)

// SHA-256 of the corresponding PDFs in frontend/storefront/public/legal-files.
const (
	registrationOfferVersion   = "d2b08988f68c1df41febeaed8789aed8aeb06f81e6fc22842dd1aafb515566e4"
	registrationMailingVersion = "f688904990a0dff2c725587ee09d4a2d66f30305e4629f1c3891b1f8baf9636a"
)

type RegistrationChoices struct {
	OfferAccepted    bool `json:"offer_accepted"`
	MailingOptIn     bool `json:"mailing_opt_in"`
	MailingDataOptIn bool `json:"mailing_data_opt_in"`
}

type RegistrationReceipt struct {
	RegistrationChoices
	OfferVersion   string    `json:"offer_version"`
	MailingVersion string    `json:"mailing_version"`
	ConfirmedAt    time.Time `json:"confirmed_at"`
	Source         string    `json:"source"`
	Email          string    `json:"email,omitempty"`
}

func (c RegistrationChoices) validate() error {
	if !c.OfferAccepted {
		return &application.Problem{Kind: application.Invalid, Code: "offer_required", Message: "offer acceptance is required"}
	}
	return nil
}

func (c RegistrationChoices) receipt(source, email string) RegistrationReceipt {
	return RegistrationReceipt{
		RegistrationChoices: c,
		OfferVersion:        registrationOfferVersion,
		MailingVersion:      registrationMailingVersion,
		ConfirmedAt:         time.Now().UTC(),
		Source:              source,
		Email:               email,
	}
}

// SignupIntent carries the chosen plan across registration and email confirmation.
type SignupIntent struct {
	PresentationPro bool   `json:"presentation_pro,omitempty"`
	Plan            string `json:"plan,omitempty"`
	Period          string `json:"period,omitempty"`
	Trial           bool   `json:"trial,omitempty"`
}

func (i SignupIntent) PlanQuery() string {
	v := url.Values{}
	if i.Trial {
		v.Set("trial", "1")
	} else if i.Plan == "standard" || i.Plan == "pro" || i.Plan == "business" {
		v.Set("plan", i.Plan)
		if i.Period == "year" {
			v.Set("period", "year")
		}
	}
	return v.Encode()
}
