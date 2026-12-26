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
	"time"
)

// Role constants matching edge authorization policies and Event Storming actor names.
const (
	RoleCustomer       = "Customer"
	RoleSupportAgent   = "SupportAgent"
	RoleReadOnlyViewer = "ReadOnlyViewer"
)

// DefaultTokenTTL defines the default lifetime of newly issued bearer tokens.
const DefaultTokenTTL = time.Hour

// ErrInvalidToken is returned for every bearer token verification failure so callers
// cannot distinguish malformed, tampered, missing-claim, or expired tokens.
var ErrInvalidToken = errors.New("http auth: invalid bearer token")

type principalContextKey struct{}

// Principal represents an authenticated caller verified at the HTTP edge.
type Principal struct {
	Subject   string `json:"sub"`
	Role      string `json:"role"`
	ExpiresAt int64  `json:"exp"`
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
	now    func() time.Time
	secret []byte
}

// NewTokenAuthority constructs a TokenAuthority backed by a copy of secret.
func NewTokenAuthority(secret []byte) (*TokenAuthority, error) {
	if len(secret) < 16 {
		return nil, errors.New("http auth: signing secret must be at least 16 bytes")
	}
	return &TokenAuthority{
		secret: slices.Clone(secret),
		now:    time.Now,
	}, nil
}

// Issue signs a bearer token encoding sub, role, and DefaultTokenTTL expiry.
func (a *TokenAuthority) Issue(subject, role string) (string, error) {
	return a.IssueWithTTL(subject, role, DefaultTokenTTL)
}

// IssueWithTTL signs a bearer token encoding sub, role, and an explicit ttl expiry.
func (a *TokenAuthority) IssueWithTTL(subject, role string, ttl time.Duration) (string, error) {
	if a == nil || len(a.secret) == 0 {
		return "", errors.New("http auth: token authority is uninitialized")
	}
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(role) == "" {
		return "", errors.New("http auth: subject and role cannot be empty")
	}
	if ttl <= 0 {
		return "", errors.New("http auth: token ttl must be positive")
	}
	claims, err := json.Marshal(Principal{
		Subject:   strings.TrimSpace(subject),
		Role:      strings.TrimSpace(role),
		ExpiresAt: a.currentTime().Add(ttl).Unix(),
	})
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(claims)
	sig := base64.RawURLEncoding.EncodeToString(signMAC(a.secret, payload))
	return payload + "." + sig, nil
}

// Verify checks a signed bearer token's signature, required claims, and expiry,
// collapsing every verification failure to ErrInvalidToken.
func (a *TokenAuthority) Verify(token string) (Principal, error) {
	if a == nil || len(a.secret) == 0 {
		return Principal{}, ErrInvalidToken
	}
	payload, sigPart, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok || payload == "" || sigPart == "" {
		return Principal{}, ErrInvalidToken
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return Principal{}, ErrInvalidToken
	}
	expected := signMAC(a.secret, payload)
	if subtle.ConstantTimeCompare(sigBytes, expected) != 1 {
		return Principal{}, ErrInvalidToken
	}
	claimsBytes, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Principal{}, ErrInvalidToken
	}
	var p Principal
	if unmErr := json.Unmarshal(claimsBytes, &p); unmErr != nil {
		return Principal{}, ErrInvalidToken
	}
	p.Subject = strings.TrimSpace(p.Subject)
	p.Role = strings.TrimSpace(p.Role)
	if p.Subject == "" || p.Role == "" || p.ExpiresAt <= 0 || a.currentTime().Unix() >= p.ExpiresAt {
		return Principal{}, ErrInvalidToken
	}
	return p, nil
}

func (a *TokenAuthority) currentTime() time.Time {
	if a != nil && a.now != nil {
		return a.now()
	}
	return time.Now()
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
			stdhttp.Error(w, "unauthorized", stdhttp.StatusUnauthorized)
			return
		}
		principal, err := auth.Verify(token)
		if err != nil {
			stdhttp.Error(w, "unauthorized", stdhttp.StatusUnauthorized)
			return
		}
		if len(allowedRoles) > 0 && !slices.Contains(allowedRoles, principal.Role) {
			stdhttp.Error(w, "forbidden", stdhttp.StatusForbidden)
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
