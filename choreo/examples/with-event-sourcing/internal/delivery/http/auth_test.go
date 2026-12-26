package http

import (
	"testing"
	"time"
)

// TestTokenAuthorityExpiryWithInjectedClock verifies token expiry strictly without sleeping.
func TestTokenAuthorityExpiryWithInjectedClock(t *testing.T) {
	t.Parallel()

	auth, err := NewTokenAuthority([]byte("0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewTokenAuthority: %v", err)
	}
	now := time.Unix(1700000000, 0)
	auth.now = func() time.Time { return now }

	tok, err := auth.IssueWithTTL("cust-1", RoleCustomer, 30*time.Second)
	if err != nil {
		t.Fatalf("IssueWithTTL: %v", err)
	}
	if _, vErr := auth.Verify(tok); vErr != nil {
		t.Fatalf("Verify(active): %v", vErr)
	}

	now = now.Add(30 * time.Second)
	if _, vErr := auth.Verify(tok); vErr != ErrInvalidToken {
		t.Fatalf("Verify(at expiry) err = %v, want ErrInvalidToken", vErr)
	}
}
