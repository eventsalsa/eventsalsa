package http

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	stdhttp "net/http"
	"slices"
	"strings"
)

// Role constants matching edge authorization policies and Event Storming actor names.
const (
	RoleCustomer       = "Customer"
	RoleSupportAgent   = "SupportAgent"
	RoleReadOnlyViewer = "ReadOnlyViewer"
)

type principalContextKey struct{}

// Principal represents an authenticated caller verified at the HTTP edge.
type Principal struct {
	Subject string `json:"sub"`
	Role    string `json:"role"`
}

// WithPrincipal attaches an authenticated principal onto ctx.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, principalContextKey{}, p)
}

// PrincipalFromContext returns the authenticated principal attached to ctx, if any.
func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	if ctx == nil {
		return Principal{}, false
	}
	p, ok := ctx.Value(principalContextKey{}).(Principal)
	if !ok || strings.TrimSpace(p.Role) == "" {
		return Principal{}, false
	}
	return p, true
}

// ActorFromContext extracts the authenticated role name for edge auditing or choreo tracing.
func ActorFromContext(ctx context.Context) string {
	p, ok := PrincipalFromContext(ctx)
	if !ok {
		return ""
	}
	return p.Role
}

// TokenAuthority issues and verifies HMAC-SHA256 signed bearer tokens for the HTTP edge.
type TokenAuthority struct {
	secret []byte
}

// NewTokenAuthority constructs a TokenAuthority backed by a copy of secret.
func NewTokenAuthority(secret []byte) (*TokenAuthority, error) {
	if len(secret) < 16 {
		return nil, errors.New("http auth: signing secret must be at least 16 bytes")
	}
	return &TokenAuthority{secret: slices.Clone(secret)}, nil
}

// Issue signs a bearer token encoding sub and role.
func (a *TokenAuthority) Issue(subject, role string) (string, error) {
	if a == nil || len(a.secret) == 0 {
		return "", errors.New("http auth: token authority is uninitialized")
	}
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(role) == "" {
		return "", errors.New("http auth: subject and role cannot be empty")
	}
	claims, err := json.Marshal(Principal{
		Subject: strings.TrimSpace(subject),
		Role:    strings.TrimSpace(role),
	})
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(claims)
	sig := base64.RawURLEncoding.EncodeToString(signMAC(a.secret, payload))
	return payload + "." + sig, nil
}

// Verify checks a signed bearer token and returns its authenticated Principal.
func (a *TokenAuthority) Verify(token string) (Principal, error) {
	if a == nil || len(a.secret) == 0 {
		return Principal{}, errors.New("http auth: token authority is uninitialized")
	}
	payload, sigPart, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok || payload == "" || sigPart == "" {
		return Principal{}, errors.New("http auth: malformed token")
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return Principal{}, errors.New("http auth: invalid token signature encoding")
	}
	expected := signMAC(a.secret, payload)
	if subtle.ConstantTimeCompare(sigBytes, expected) != 1 {
		return Principal{}, errors.New("http auth: invalid token signature")
	}
	claimsBytes, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Principal{}, errors.New("http auth: invalid token claims encoding")
	}
	var p Principal
	if unmErr := json.Unmarshal(claimsBytes, &p); unmErr != nil {
		return Principal{}, errors.New("http auth: invalid token claims")
	}
	p.Subject = strings.TrimSpace(p.Subject)
	p.Role = strings.TrimSpace(p.Role)
	if p.Subject == "" || p.Role == "" {
		return Principal{}, errors.New("http auth: missing subject or role")
	}
	return p, nil
}

func signMAC(secret []byte, payload string) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func authenticateAndAuthorize(
	auth *TokenAuthority,
	allowedRoles []string,
	next stdhttp.HandlerFunc,
) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		token, ok := bearerToken(r.Header.Get("Authorization"))
		if !ok || auth == nil {
			stdhttp.Error(w, "missing or invalid bearer token", stdhttp.StatusUnauthorized)
			return
		}
		principal, err := auth.Verify(token)
		if err != nil {
			stdhttp.Error(w, "invalid bearer token", stdhttp.StatusUnauthorized)
			return
		}
		if len(allowedRoles) > 0 && !slices.Contains(allowedRoles, principal.Role) {
			stdhttp.Error(w, "insufficient role permissions", stdhttp.StatusForbidden)
			return
		}
		next(w, r.WithContext(WithPrincipal(r.Context(), principal)))
	}
}

func bearerToken(header string) (string, bool) {
	prefix, token, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(prefix, "Bearer") || strings.TrimSpace(token) == "" {
		return "", false
	}
	return strings.TrimSpace(token), true
}
