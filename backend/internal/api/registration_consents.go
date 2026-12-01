package api

type registrationChoices struct {
	OfferAccepted    bool `json:"offer_accepted"`
	MailingOptIn     bool `json:"mailing_opt_in"`
	MailingDataOptIn bool `json:"mailing_data_opt_in"`
}

type signupIntent struct {
	Plan   string `json:"plan,omitempty"`
	Period string `json:"period,omitempty"`
	Trial  bool   `json:"trial,omitempty"`
}
