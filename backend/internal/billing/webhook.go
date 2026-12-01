package billing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// Webhook redelivers the provider notification through the same endpoint.
type Webhook struct {
	BaseURL string
}

func (w Webhook) Redeliver(ctx context.Context, paymentID, status string) error {
	body, err := json.Marshal(map[string]any{
		"type":   "notification",
		"event":  "payment." + status,
		"object": map[string]string{"id": paymentID},
	})
	if err != nil {
		return fmt.Errorf("marshal notification: %w", err)
	}
	url := w.BaseURL + "/api/v1/billing/webhooks/yookassa"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("post webhook: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("webhook answered %d", resp.StatusCode)
	}
	return nil
}
