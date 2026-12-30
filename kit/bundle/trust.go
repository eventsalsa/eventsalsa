package bundle

import (
	"crypto/ed25519"
	"fmt"
)

// DefaultKeyID is the key identifier for the primary embedded release signing key.
const DefaultKeyID = "2026-01"

const defaultPublicKeyPEM = `-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEAN53r6Q58jks6bUM0UxZ/R9/uZuwk/JGR5fXT1EuQLtk=
-----END PUBLIC KEY-----
`

// DefaultKeySet returns the embedded Ed25519 trust root used to verify signed
// Eventsalsa style and add-on release manifests.
func DefaultKeySet() KeySet {
	pub, err := ParsePublicKeyPEM([]byte(defaultPublicKeyPEM))
	if err != nil {
		panic(fmt.Sprintf("bundle: invalid embedded public key %q: %v", DefaultKeyID, err))
	}
	return KeySet{
		Keys: map[string]ed25519.PublicKey{
			DefaultKeyID: pub,
		},
		Revoked: map[string]bool{},
	}
}
