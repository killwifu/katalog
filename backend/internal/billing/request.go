package billing

import (
	"encoding/json"

	"katalog/backend/internal/payment"
)

type Receipt struct {
	Customer ReceiptCustomer `json:"customer"`
	Items    []ReceiptItem   `json:"items"`
	Internet bool            `json:"internet"`
}

type ReceiptCustomer struct {
	Email string `json:"email"`
}

type ReceiptItem struct {
	Description    string         `json:"description"`
	Amount         payment.Amount `json:"amount"`
	Quantity       int            `json:"quantity"`
	VATCode        int            `json:"vat_code"`
	PaymentMode    string         `json:"payment_mode"`
	PaymentSubject string         `json:"payment_subject"`
	Measure        string         `json:"measure"`
}

type CreatePaymentRequest struct {
	Amount      payment.Amount `json:"amount"`
	Capture     bool           `json:"capture"`
	Description string         `json:"description,omitempty"`
	Receipt     *Receipt       `json:"receipt,omitempty"`
	// Confirmation — redirect-подтверждение для первого платежа.
	Confirmation *payment.Confirmation `json:"confirmation,omitempty"`
	// SavePaymentMethod — сохранить способ оплаты для рекуррентных списаний.
	SavePaymentMethod bool `json:"save_payment_method,omitempty"`
	// PaymentMethodID — сохранённый способ оплаты (рекуррентный платёж без 3DS).
	PaymentMethodID string            `json:"payment_method_id,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

func (*Client) EncodePayment(in payment.Request) ([]byte, error) {
	amount := payment.Amount{Value: payment.FormatKopecks(in.Amount), Currency: in.Currency}
	out := CreatePaymentRequest{
		Amount: amount, Capture: true, Description: in.Description,
		PaymentMethodID: in.PaymentMethodID, Metadata: in.Metadata,
	}
	if in.ReturnURL != "" {
		out.Confirmation = &payment.Confirmation{Type: "redirect", ReturnURL: in.ReturnURL}
	}
	if in.ReceiptEmail != "" {
		out.Receipt = &Receipt{
			Customer: ReceiptCustomer{Email: in.ReceiptEmail},
			Internet: true,
			Items: []ReceiptItem{{
				Description: in.ReceiptDescription, Amount: amount, Quantity: 1,
				VATCode: in.ReceiptVATCode, PaymentMode: "full_payment",
				PaymentSubject: "service", Measure: "piece",
			}},
		}
	}
	return json.Marshal(out)
}
