// Package gateways provides Outbound ACL HTTP adapters for third-party external systems.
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

// PaymentRequest carries the domain-owned inputs translated into the PaymentGateway wire format.
type PaymentRequest struct {
	InvoiceID  string
	TotalCents int64
}

// PaymentGateway requests payment collection from the external payment provider.
type PaymentGateway interface {
	RequestPayment(ctx context.Context, req PaymentRequest) error
}

// HTTPPaymentGateway implements PaymentGateway over HTTP using an injected transport client.
type HTTPPaymentGateway struct {
	client  *http.Client
	baseURL string
}

// NewHTTPPaymentGateway constructs an Outbound ACL adapter targeting baseURL.
func NewHTTPPaymentGateway(baseURL string, client *http.Client) (*HTTPPaymentGateway, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return nil, errors.New("payment gateway: baseURL is required")
	}
	if client == nil {
		return nil, errors.New("payment gateway: http client is required")
	}
	return &HTTPPaymentGateway{baseURL: trimmed, client: client}, nil
}

// RequestPayment translates PaymentRequest to the provider's JSON contract and surfaces HTTP >= 400 as errors.
func (g *HTTPPaymentGateway) RequestPayment(ctx context.Context, req PaymentRequest) error {
	body, err := json.Marshal(map[string]any{
		"invoice_reference": req.InvoiceID,
		"amount_cents":      req.TotalCents,
		"currency":          "USD",
	})
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/v1/payments", bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := g.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("payment gateway HTTP status %d", resp.StatusCode)
	}
	return nil
}
