// Package http provides the HTTP delivery edge and authenticated webhook ingress for invoicing.
package http

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

const (
	// RoleAccountant represents human accountants dispatching IssueInvoice, SendInvoice, VoidInvoice.
	RoleAccountant = "Accountant"
	// RoleAuditor represents read-only viewers querying invoice summaries.
	RoleAuditor = "Auditor"
)

type principalContextKey struct{}

// Principal holds authenticated caller identity resolved at the HTTP delivery edge.
type Principal struct {
	Subject string `json:"sub"`
	Role    string `json:"role"`
}

// ActorFromContext extracts the authenticated choreo actor name from ctx.
func ActorFromContext(ctx context.Context) string {
	p, ok := ctx.Value(principalContextKey{}).(Principal)
	if !ok {
		return ""
	}
	return p.Role
}

// TokenAuthority signs and verifies minimal HMAC-SHA256 bearer tokens.
type TokenAuthority struct {
	secret []byte
}

// NewTokenAuthority constructs a TokenAuthority with a defensive copy of secret.
func NewTokenAuthority(secret []byte) (*TokenAuthority, error) {
	if len(secret) < 16 {
		return nil, errors.New("auth: secret must be at least 16 bytes")
	}
	cp := make([]byte, len(secret))
	copy(cp, secret)
	return &TokenAuthority{secret: cp}, nil
}

// Issue encodes and signs a bearer token for subject and role.
func (a *TokenAuthority) Issue(subject, role string) (string, error) {
	payload, err := json.Marshal(Principal{Subject: subject, Role: role})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding.EncodeToString(payload)
	sig := a.sign(enc)
	return enc + "." + sig, nil
}

// Verify checks the HMAC signature and returns the decoded Principal.
func (a *TokenAuthority) Verify(token string) (Principal, error) {
	enc, sig, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok || enc == "" || sig == "" {
		return Principal{}, errors.New("malformed token")
	}
	if !hmac.Equal([]byte(sig), []byte(a.sign(enc))) {
		return Principal{}, errors.New("invalid signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return Principal{}, errors.New("invalid payload")
	}
	var p Principal
	if err := json.Unmarshal(raw, &p); err != nil {
		return Principal{}, errors.New("invalid claims")
	}
	if p.Subject == "" || p.Role == "" {
		return Principal{}, errors.New("incomplete claims")
	}
	return p, nil
}

func (a *TokenAuthority) sign(payload string) string {
	mac := hmac.New(sha256.New, a.secret)
	_, _ = mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *TokenAuthority) requireRole(role string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
		token, ok := strings.CutPrefix(authHeader, "Bearer ")
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		p, err := a.Verify(token)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if role != "" && p.Role != role {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		ctx := context.WithValue(r.Context(), principalContextKey{}, p)
		next(w, r.WithContext(ctx))
	}
}
