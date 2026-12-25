// Package messaging defines the canonical metadata envelope typology and
// topic-independent AAD framing for messages crossing async transport
// boundaries (such as Watermill routers and transactional outboxes).
//
// It relies solely on the Go standard library so eventsalsa.dev/cqrs stays
// free of broker, driver, and encryption backend dependencies.
package messaging

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Canonical metadata header keys attached to transport messages.
const (
	MetaKind          = "eventsalsa_kind"
	MetaScope         = "eventsalsa_scope"
	MetaType          = "eventsalsa_type"
	MetaBC            = "eventsalsa_bc"
	MetaContentType   = "eventsalsa_content_type"
	MetaTraceID       = "eventsalsa_trace_id"
	MetaCausationID   = "eventsalsa_causation_id"
	MetaEventID       = "eventsalsa_event_id"
	MetaEncryption    = "eventsalsa_encryption"
	MetaEncVersion    = "eventsalsa_enc_v"
	MetaEncScope      = "eventsalsa_enc_scope"
	MetaEncScopeID    = "eventsalsa_enc_scope_id"
	MetaEncKeyVersion = "eventsalsa_enc_kv"
	MetaEncKEKID      = "eventsalsa_enc_kek_id"
	MetaEncWrappedDEK = "eventsalsa_enc_wrapped_dek"
)

var (
	encAllKeys = []string{
		MetaEncVersion,
		MetaEncScope,
		MetaEncScopeID,
		MetaEncKeyVersion,
		MetaEncKEKID,
		MetaEncWrappedDEK,
	}
	encStatefulKeys = []string{
		MetaEncScope,
		MetaEncScopeID,
		MetaEncKeyVersion,
	}
	encTransitKeys = []string{
		MetaEncKEKID,
		MetaEncWrappedDEK,
	}
)

// Sentinel errors returned by Envelope validation, mapping, and BuildAAD.
var (
	// ErrInvalidEnvelope indicates an Envelope failed structural or enum validation.
	ErrInvalidEnvelope = errors.New("messaging: invalid envelope")

	// ErrNilMetadata indicates a nil metadata map was passed to ApplyToMap or ParseFromMap.
	ErrNilMetadata = errors.New("messaging: metadata map cannot be nil")

	// ErrInvalidEncryption indicates invalid or inconsistent encryption mode metadata.
	ErrInvalidEncryption = errors.New("messaging: invalid encryption metadata")

	// ErrInvalidAADInput indicates an empty or whitespace-only input was passed to BuildAAD.
	ErrInvalidAADInput = errors.New("messaging: invalid AAD input")
)

// Kind identifies whether a transport message represents a command or an event.
type Kind string

// Supported message kinds.
const (
	KindCommand Kind = "command"
	KindEvent   Kind = "event"
)

// Valid reports whether k is a supported Kind.
func (k Kind) Valid() bool {
	switch k {
	case KindCommand, KindEvent:
		return true
	default:
		return false
	}
}

// Scope identifies whether a message is internal to a bounded context or a public contract.
type Scope string

// Supported message scopes.
const (
	ScopeInternal Scope = "internal"
	ScopeContract Scope = "contract"
)

// Valid reports whether s is a supported Scope.
func (s Scope) Valid() bool {
	switch s {
	case ScopeInternal, ScopeContract:
		return true
	default:
		return false
	}
}

// ContentType identifies the serialization format of the message payload.
type ContentType string

// Supported payload content types.
const (
	ContentTypeJSON     ContentType = "application/json"
	ContentTypeProtobuf ContentType = "application/protobuf"
)

// Valid reports whether c is a supported ContentType.
func (c ContentType) Valid() bool {
	switch c {
	case ContentTypeJSON, ContentTypeProtobuf:
		return true
	default:
		return false
	}
}

// EncryptionMode identifies how the message payload is encrypted at rest or in transit.
type EncryptionMode string

// Supported encryption modes.
const (
	EncryptionNone    EncryptionMode = "none"
	EncryptionEntity  EncryptionMode = "entity"
	EncryptionBucket  EncryptionMode = "bucket"
	EncryptionTransit EncryptionMode = "transit"
)

// Valid reports whether m is a supported EncryptionMode.
func (m EncryptionMode) Valid() bool {
	switch m {
	case EncryptionNone, EncryptionEntity, EncryptionBucket, EncryptionTransit:
		return true
	default:
		return false
	}
}

// EncryptionHeader carries mode-specific encryption parameters for an Envelope.
//
// EncryptionEntity and EncryptionBucket use Scope, ScopeID, and KeyVersion.
// EncryptionTransit uses KEKID and WrappedDEK. Version is an optional header
// format version shared across encrypted modes.
type EncryptionHeader struct {
	Version    string
	Scope      string
	ScopeID    string
	KEKID      string
	WrappedDEK string
	KeyVersion int
}

// Envelope represents canonical metadata attached to messages crossing async
// transport boundaries (such as Watermill messages and transactional outboxes).
type Envelope struct {
	Kind        Kind
	Scope       Scope
	Type        string
	BC          string
	ContentType ContentType
	TraceID     string
	CausationID string
	EventID     string
	Encryption  EncryptionMode
	Enc         EncryptionHeader
}

// Validate checks that all enum values, required fields, optional identifiers,
// and mode-specific encryption fields on e are valid and consistent.
//
//nolint:gocritic // value receiver matches the package API so non-addressable Envelope literals can be validated.
func (e Envelope) Validate() error {
	if !e.Kind.Valid() {
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidEnvelope, e.Kind)
	}
	if !e.Scope.Valid() {
		return fmt.Errorf("%w: unknown scope %q", ErrInvalidEnvelope, e.Scope)
	}
	if isBlank(e.Type) {
		return fmt.Errorf("%w: type must be non-empty", ErrInvalidEnvelope)
	}
	if isBlank(e.BC) {
		return fmt.Errorf("%w: bc must be non-empty", ErrInvalidEnvelope)
	}
	if isBlank(string(e.ContentType)) || !e.ContentType.Valid() {
		return fmt.Errorf("%w: invalid content type %q", ErrInvalidEnvelope, e.ContentType)
	}
	if err := validateOptionalID("trace_id", e.TraceID); err != nil {
		return err
	}
	if err := validateOptionalID("causation_id", e.CausationID); err != nil {
		return err
	}
	if err := validateOptionalID("event_id", e.EventID); err != nil {
		return err
	}
	return validateEncryption(e.Encryption, &e.Enc)
}

func validateOptionalID(name, value string) error {
	if value != "" && isBlank(value) {
		return fmt.Errorf("%w: %s must not be whitespace-only", ErrInvalidEnvelope, name)
	}
	return nil
}

func validateEncryption(mode EncryptionMode, h *EncryptionHeader) error {
	if !mode.Valid() {
		return fmt.Errorf("%w: unknown encryption mode %q", ErrInvalidEncryption, mode)
	}
	if mode == EncryptionNone {
		if *h != (EncryptionHeader{}) {
			return fmt.Errorf("%w: encryption header fields must be empty for mode %q", ErrInvalidEncryption, mode)
		}
		return nil
	}
	if h.Version != "" && isBlank(h.Version) {
		return fmt.Errorf("%w: version must not be whitespace-only", ErrInvalidEncryption)
	}
	switch mode {
	case EncryptionEntity, EncryptionBucket:
		return validateStatefulEncryption(mode, h)
	case EncryptionTransit:
		return validateTransitEncryption(h)
	case EncryptionNone:
		return nil
	default:
		return fmt.Errorf("%w: unknown encryption mode %q", ErrInvalidEncryption, mode)
	}
}

func validateStatefulEncryption(mode EncryptionMode, h *EncryptionHeader) error {
	if isBlank(h.Scope) {
		return fmt.Errorf("%w: scope is required for mode %q", ErrInvalidEncryption, mode)
	}
	if isBlank(h.ScopeID) {
		return fmt.Errorf("%w: scope_id is required for mode %q", ErrInvalidEncryption, mode)
	}
	if h.KeyVersion <= 0 {
		return fmt.Errorf("%w: key_version must be positive for mode %q", ErrInvalidEncryption, mode)
	}
	if h.KEKID != "" || h.WrappedDEK != "" {
		return fmt.Errorf("%w: transit fields must be empty for mode %q", ErrInvalidEncryption, mode)
	}
	return nil
}

func validateTransitEncryption(h *EncryptionHeader) error {
	if isBlank(h.KEKID) {
		return fmt.Errorf("%w: kek_id is required for mode %q", ErrInvalidEncryption, EncryptionTransit)
	}
	if isBlank(h.WrappedDEK) {
		return fmt.Errorf("%w: wrapped_dek is required for mode %q", ErrInvalidEncryption, EncryptionTransit)
	}
	if h.Scope != "" || h.ScopeID != "" || h.KeyVersion != 0 {
		return fmt.Errorf("%w: entity/bucket fields must be empty for mode %q", ErrInvalidEncryption, EncryptionTransit)
	}
	return nil
}

// ApplyToMap validates e and writes its canonical headers into dst.
//
// Unrelated keys in dst are preserved untouched. Empty optional causation keys
// and inapplicable or stale encryption keys (including all MetaEnc* keys when
// Encryption is EncryptionNone) are deleted so reused maps stay consistent.
//
//nolint:gocritic // value receiver matches the package API so non-addressable Envelope literals can be applied directly.
func (e Envelope) ApplyToMap(dst map[string]string) error {
	if dst == nil {
		return ErrNilMetadata
	}
	if err := e.Validate(); err != nil {
		return err
	}

	dst[MetaKind] = string(e.Kind)
	dst[MetaScope] = string(e.Scope)
	dst[MetaType] = e.Type
	dst[MetaBC] = e.BC
	dst[MetaContentType] = string(e.ContentType)
	dst[MetaEncryption] = string(e.Encryption)

	setOrDelete(dst, MetaTraceID, e.TraceID)
	setOrDelete(dst, MetaCausationID, e.CausationID)
	setOrDelete(dst, MetaEventID, e.EventID)

	applyEncryptionToMap(dst, e.Encryption, &e.Enc)
	return nil
}

func applyEncryptionToMap(dst map[string]string, mode EncryptionMode, h *EncryptionHeader) {
	for _, k := range encAllKeys {
		delete(dst, k)
	}
	if mode == EncryptionNone {
		return
	}
	if h.Version != "" {
		dst[MetaEncVersion] = h.Version
	}
	switch mode {
	case EncryptionEntity, EncryptionBucket:
		dst[MetaEncScope] = h.Scope
		dst[MetaEncScopeID] = h.ScopeID
		dst[MetaEncKeyVersion] = strconv.Itoa(h.KeyVersion)
	case EncryptionTransit:
		dst[MetaEncKEKID] = h.KEKID
		dst[MetaEncWrappedDEK] = h.WrappedDEK
	case EncryptionNone:
	}
}

func setOrDelete(dst map[string]string, key, value string) {
	if value == "" {
		delete(dst, key)
		return
	}
	dst[key] = value
}

// ParseFromMap extracts and validates an Envelope from src.
//
// MetaEncryption must be present in src; otherwise ErrInvalidEncryption is returned.
// Any unrelated keys present in src are ignored and left untouched.
func ParseFromMap(src map[string]string) (Envelope, error) {
	if src == nil {
		return Envelope{}, ErrNilMetadata
	}

	env := Envelope{
		Kind:        Kind(src[MetaKind]),
		Scope:       Scope(src[MetaScope]),
		Type:        src[MetaType],
		BC:          src[MetaBC],
		ContentType: ContentType(src[MetaContentType]),
		TraceID:     src[MetaTraceID],
		CausationID: src[MetaCausationID],
		EventID:     src[MetaEventID],
	}

	rawEnc, ok := src[MetaEncryption]
	if !ok {
		return Envelope{}, fmt.Errorf("%w: missing %s", ErrInvalidEncryption, MetaEncryption)
	}
	env.Encryption = EncryptionMode(rawEnc)

	header, err := parseEncryptionFromMap(src, env.Encryption)
	if err != nil {
		return Envelope{}, err
	}
	env.Enc = header

	if err := env.Validate(); err != nil {
		return Envelope{}, err
	}
	return env, nil
}

func parseEncryptionFromMap(src map[string]string, mode EncryptionMode) (EncryptionHeader, error) {
	if !mode.Valid() {
		return EncryptionHeader{}, fmt.Errorf("%w: unknown encryption mode %q", ErrInvalidEncryption, mode)
	}
	if mode == EncryptionNone {
		if err := rejectPresentKeys(src, encAllKeys, mode); err != nil {
			return EncryptionHeader{}, err
		}
		return EncryptionHeader{}, nil
	}

	h := EncryptionHeader{Version: src[MetaEncVersion]}
	switch mode {
	case EncryptionEntity, EncryptionBucket:
		if err := rejectPresentKeys(src, encTransitKeys, mode); err != nil {
			return EncryptionHeader{}, err
		}
		h.Scope = src[MetaEncScope]
		h.ScopeID = src[MetaEncScopeID]
		kvRaw, ok := src[MetaEncKeyVersion]
		if !ok {
			return EncryptionHeader{}, fmt.Errorf("%w: missing %s for mode %q", ErrInvalidEncryption, MetaEncKeyVersion, mode)
		}
		kv, err := parsePositiveIntStrict(kvRaw)
		if err != nil {
			return EncryptionHeader{}, err
		}
		h.KeyVersion = kv
	case EncryptionTransit:
		if err := rejectPresentKeys(src, encStatefulKeys, mode); err != nil {
			return EncryptionHeader{}, err
		}
		h.KEKID = src[MetaEncKEKID]
		h.WrappedDEK = src[MetaEncWrappedDEK]
	case EncryptionNone:
	}
	return h, nil
}

func rejectPresentKeys(src map[string]string, keys []string, mode EncryptionMode) error {
	for _, k := range keys {
		if _, exists := src[k]; exists {
			return fmt.Errorf("%w: unexpected header %q for encryption mode %q", ErrInvalidEncryption, k, mode)
		}
	}
	return nil
}

func parsePositiveIntStrict(raw string) (int, error) {
	if raw == "" {
		return 0, fmt.Errorf("%w: %s must be a positive integer", ErrInvalidEncryption, MetaEncKeyVersion)
	}
	if raw[0] == '0' {
		return 0, fmt.Errorf("%w: %s must not have leading zeros: %q", ErrInvalidEncryption, MetaEncKeyVersion, raw)
	}
	for i := range len(raw) {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, fmt.Errorf("%w: %s must contain digits only: %q", ErrInvalidEncryption, MetaEncKeyVersion, raw)
		}
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("%w: %s must be a positive integer: %q", ErrInvalidEncryption, MetaEncKeyVersion, raw)
	}
	return v, nil
}

// BuildAAD builds a canonical, length-prefixed, topic-independent additional
// authenticated data (AAD) byte slice for envelope encryption.
//
// Physical transport topic names are intentionally excluded so forwarder
// re-publishes preserve AAD across topics.
func BuildAAD(msgUUID, msgType, bc string) ([]byte, error) {
	if isBlank(msgUUID) || isBlank(msgType) || isBlank(bc) {
		return nil, fmt.Errorf("%w: msgUUID, msgType, and bc must be non-empty", ErrInvalidAADInput)
	}
	encoded := fmt.Sprintf("es1:%d:%s:%d:%s:%d:%s",
		len(msgUUID), msgUUID,
		len(msgType), msgType,
		len(bc), bc,
	)
	return []byte(encoded), nil
}

func isBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}
