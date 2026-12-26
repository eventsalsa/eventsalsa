package gateways

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// HighValueAlert carries the data translated into the EmailNotifier HTTP contract.
type HighValueAlert struct {
	InvoiceID  string
	TotalCents int64
}

// EmailNotifier dispatches outbound alerts for high-value invoices.
type EmailNotifier interface {
	SendHighValueAlert(ctx context.Context, alert HighValueAlert) error
}

// HTTPEmailNotifier implements EmailNotifier over HTTP using an injected transport client.
type HTTPEmailNotifier struct {
	client  *http.Client
	baseURL string
}

// NewHTTPEmailNotifier constructs an Outbound ACL adapter targeting baseURL.
func NewHTTPEmailNotifier(baseURL string, client *http.Client) (*HTTPEmailNotifier, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return nil, errors.New("email notifier: baseURL is required")
	}
	if client == nil {
		return nil, errors.New("email notifier: http client is required")
	}
	return &HTTPEmailNotifier{baseURL: trimmed, client: client}, nil
}

// SendHighValueAlert translates HighValueAlert to the email provider's JSON contract.
func (n *HTTPEmailNotifier) SendHighValueAlert(ctx context.Context, alert HighValueAlert) error {
	body, err := json.Marshal(map[string]any{
		"template":     "high-value-invoice",
		"invoice_id":   alert.InvoiceID,
		"total_cents":  alert.TotalCents,
		"subject_line": "High-value invoice dispatched",
	})
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, n.baseURL+"/v1/alerts", bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := n.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("email notifier HTTP status %d", resp.StatusCode)
	}
	return nil
}
