// Package billing — клиент REST API ЮKassa (https://yookassa.ru/developers).
// Уведомления (вебхуки) ЮKassa не подписаны, поэтому каждое уведомление
// перепроверяется прямым запросом GET /payments/{id} к API ЮKassa —
// обработчик вебхука доверяет только этому ответу.
package billing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"katalog/backend/internal/payment"
	"net/http"
	"net/url"
	"time"
)

type Client struct {
	baseURL   string
	shopID    string
	secretKey string
	http      *http.Client
}

func New(baseURL, shopID, secretKey string) *Client {
	return &Client{
		baseURL:   baseURL,
		shopID:    shopID,
		secretKey: secretKey,
		http:      &http.Client{Timeout: 15 * time.Second},
	}
}

// Enabled — заданы ли учётные данные ЮKassa (иначе платежи выключены).
func (c *Client) Enabled() bool {
	return c.shopID != "" && c.secretKey != ""
}

// CreatePaymentJSON отправляет сохранённое тело запроса оплаты.
func (c *Client) CreatePaymentJSON(ctx context.Context, idempotenceKey string, body []byte) (payment.Payment, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/payments", bytes.NewReader(body))
	if err != nil {
		return payment.Payment{}, fmt.Errorf("build create payment request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Idempotence-Key", idempotenceKey)
	return c.do(httpReq)
}

// GetPayment возвращает актуальное состояние платежа из ЮKassa.
func (c *Client) GetPayment(ctx context.Context, id string) (payment.Payment, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/payments/"+url.PathEscape(id), nil)
	if err != nil {
		return payment.Payment{}, fmt.Errorf("build get payment request: %w", err)
	}
	return c.do(httpReq)
}

type responseError struct {
	method string
	path   string
	status int
}

func (e *responseError) Error() string {
	return fmt.Sprintf("yookassa %s %s: status %d", e.method, e.path, e.status)
}

// Is distinguishes definite rejection from an unknown result after dispatch.
func (e *responseError) Is(target error) bool {
	if target != payment.ErrRejected {
		return false
	}
	switch e.status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden,
		http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusUnprocessableEntity:
		return true
	default:
		return false
	}
}

func (c *Client) do(req *http.Request) (payment.Payment, error) {
	req.SetBasicAuth(c.shopID, c.secretKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return payment.Payment{}, fmt.Errorf("yookassa %s %s: %w", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return payment.Payment{}, fmt.Errorf("yookassa read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return payment.Payment{}, &responseError{method: req.Method, path: req.URL.Path, status: resp.StatusCode}
	}
	var p payment.Payment
	if err := json.Unmarshal(raw, &p); err != nil {
		return payment.Payment{}, fmt.Errorf("yookassa decode response: %w", err)
	}
	return p, nil
}
