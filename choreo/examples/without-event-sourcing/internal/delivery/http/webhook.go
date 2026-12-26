package http

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public/commands"
	"eventsalsa.dev/cqrs/command"
)

// SignatureHeader carries the hex-encoded HMAC-SHA256 digest of the raw webhook body.
const SignatureHeader = "X-Gateway-Signature"

// WebhookVerifier authenticates inbound PaymentGateway webhook deliveries using HMAC-SHA256.
type WebhookVerifier struct {
	secret []byte
}

// NewWebhookVerifier constructs a WebhookVerifier with a defensive copy of secret.
func NewWebhookVerifier(secret []byte) (*WebhookVerifier, error) {
	if len(secret) < 16 {
		return nil, errors.New("webhook: secret must be at least 16 bytes")
	}
	cp := make([]byte, len(secret))
	copy(cp, secret)
	return &WebhookVerifier{secret: cp}, nil
}

// Sign computes the hex-encoded HMAC-SHA256 signature for body.
func (v *WebhookVerifier) Sign(body []byte) string {
	mac := hmac.New(sha256.New, v.secret)
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// Verify compares sig against the computed HMAC-SHA256 signature using constant-time equality.
func (v *WebhookVerifier) Verify(body []byte, sig string) bool {
	expected := v.Sign(body)
	return hmac.Equal([]byte(strings.ToLower(strings.TrimSpace(sig))), []byte(expected))
}

type settlementWebhookPayload struct {
	InvoiceRef  string `json:"invoice_reference"`
	Result      string `json:"result"`
	Reason      string `json:"reason"`
	AmountCents int64  `json:"amount_cents"`
}

func handleSettlementWebhook(cmds *command.Bus, verifier *WebhookVerifier) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid request")
			return
		}
		if !verifier.Verify(body, r.Header.Get(SignatureHeader)) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		var payload settlementWebhookPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			writeError(w, http.StatusBadRequest, "invalid payload")
			return
		}
		cmd := commands.RecordSettlement{
			InvoiceID:   strings.TrimSpace(payload.InvoiceRef),
			Status:      strings.TrimSpace(payload.Result),
			AmountCents: payload.AmountCents,
			Reason:      strings.TrimSpace(payload.Reason),
		}
		if err := cmds.Dispatch(r.Context(), cmd); err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
	}
}
