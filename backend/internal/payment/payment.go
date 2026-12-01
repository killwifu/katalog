// Package payment defines the payment gateway contract and idempotency policy.
package payment

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var ErrRejected = errors.New("payment rejected")

const (
	// Статусы платежа ЮKassa.
	StatusPending   = "pending"
	StatusSucceeded = "succeeded"
	StatusCanceled  = "canceled"

	// ЮKassa помнит ключ 24 часа. Оставляем запас для задержек, чтобы
	// повтор после истечения срока не создал ещё один платёж.
	PaymentRetryWindow       = 23 * time.Hour
	ManualCheckoutAbandonAge = 24 * time.Hour
)

type Amount struct {
	Value    string `json:"value"` // десятичная строка: "490.00"
	Currency string `json:"currency"`
}

type Confirmation struct {
	Type            string `json:"type"`
	ReturnURL       string `json:"return_url,omitempty"`
	ConfirmationURL string `json:"confirmation_url,omitempty"`
}

type PaymentMethod struct {
	ID    string `json:"id"`
	Saved bool   `json:"saved"`
}

type Payment struct {
	ID            string            `json:"id"`
	Status        string            `json:"status"`
	Amount        Amount            `json:"amount"`
	Confirmation  *Confirmation     `json:"confirmation,omitempty"`
	PaymentMethod *PaymentMethod    `json:"payment_method,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
}

// MatchesAttempt проверяет привязку ответа провайдера к нашей записи.
func (p Payment) MatchesAttempt(paymentID, shopID string, amount int64, currency string) bool {
	remoteShop := p.Metadata["shop_id"]
	return p.ID != "" && p.Metadata["payment_id"] == paymentID &&
		(remoteShop == "" || remoteShop == shopID) &&
		p.Amount == (Amount{Value: FormatKopecks(amount), Currency: currency})
}

// Request is encoded by the gateway once, before the attempt is persisted.
// A replay sends the saved bytes with the same idempotency key.
type Request struct {
	Amount             int64
	Currency           string
	Description        string
	ReturnURL          string
	ReceiptEmail       string
	ReceiptDescription string
	ReceiptVATCode     int
	PaymentMethodID    string
	Metadata           map[string]string
}

type Gateway interface {
	Enabled() bool
	EncodePayment(Request) ([]byte, error)
	CreatePaymentJSON(context.Context, string, []byte) (Payment, error)
	GetPayment(context.Context, string) (Payment, error)
}

// FormatKopecks — сумма в копейках в десятичную строку ЮKassa ("490.00").
func FormatKopecks(k int64) string {
	return fmt.Sprintf("%d.%02d", k/100, k%100)
}
