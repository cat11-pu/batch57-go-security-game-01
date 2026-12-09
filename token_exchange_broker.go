package task

import "errors"

// Sentinel errors returned by Broker.
var (
	ErrInvalidConfig      = errors.New("invalid config")
	ErrTenantExists       = errors.New("tenant already exists")
	ErrTenantUnknown      = errors.New("tenant is unknown")
	ErrInvalidBinding     = errors.New("subject and actor must be non-empty")
	ErrBindingConflict    = errors.New("subject and actor must differ")
	ErrInvalidTTL         = errors.New("ttl is invalid")
	ErrQuotaExceeded      = errors.New("tenant quota exceeded")
	ErrCapacityExceeded   = errors.New("token capacity exceeded")
	ErrGenerationMissing  = errors.New("generation must be explicit")
	ErrGenerationStale    = errors.New("generation is stale")
	ErrGenerationUnknown  = errors.New("generation is ahead of tenant")
	ErrRotationRegression = errors.New("rotation cannot regress or repeat")
	ErrTokenUnknown       = errors.New("token is unknown")
	ErrTokenRedeemed      = errors.New("token was already redeemed")
	ErrTokenRevoked       = errors.New("token was revoked")
	ErrTokenExpired       = errors.New("token has expired")
	ErrSubjectMismatch    = errors.New("subject does not match token binding")
	ErrReplaySaturated    = errors.New("replay table is saturated")
	ErrInvalidSnapshot    = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config bounds the hard limits of a Broker.
type Config struct {
	MaxTenants int    `json:"max_tenants"`
	MaxTokens  int    `json:"max_tokens"`
	MaxTTL     uint64 `json:"max_ttl"`
	MaxReplay  int    `json:"max_replay"`
}

// Stats is a point-in-time counter view. It is copied, never shared.
type Stats struct {
	Tenants      int    `json:"tenants"`
	ActiveTokens int    `json:"active_tokens"`
	Issued       uint64 `json:"issued"`
	Exchanged    uint64 `json:"exchanged"`
	Revoked      uint64 `json:"revoked"`
	Expired      uint64 `json:"expired"`
	Rejected     uint64 `json:"rejected"`
	Rotations    uint64 `json:"rotations"`
}

// TenantInfo is a read-only view of one tenant.
type TenantInfo struct {
	Name       string
	Quota      int
	Generation uint64
	Active     int
	Replay     int
}

// Token is the public handle of a freshly issued or exchanged token.
type Token struct {
	JTI        uint64
	Tenant     string
	Subject    string
	Actor      string
	Generation uint64
	Expires    uint64
}

// TokenInfo is a read-only view of one token held by the broker.
type TokenInfo struct {
	JTI        uint64
	Tenant     string
	Subject    string
	Actor      string
	Generation uint64
	Expires    uint64
	Active     bool
	Redeemed   bool
	Revoked    bool
	Expired    bool
}

// Broker is a concurrent token exchange state machine with snapshots.
type Broker struct{}

// NewBroker validates cfg and returns an empty Broker.
func NewBroker(cfg Config) (*Broker, error) {
	return &Broker{}, nil
}

// RegisterTenant creates a tenant with a positive quota and generation 1.
func (b *Broker) RegisterTenant(name string, quota int) error {
	return errNotImplemented
}

// Issue reserves one quota slot and returns a token bound to subject and actor.
func (b *Broker) Issue(tenant, subject, actor string, gen uint64, ttl, now uint64) (Token, error) {
	return Token{}, errNotImplemented
}

// Exchange redeems one live token exactly once and issues a successor that
// keeps the subject but moves to a new actor.
func (b *Broker) Exchange(tenant string, jti, gen uint64, subject, actor string, ttl, now uint64) (Token, error) {
	return Token{}, errNotImplemented
}

// Revoke retires an active token without recording a replay entry.
func (b *Broker) Revoke(tenant string, jti uint64) error {
	return errNotImplemented
}

// Rotate moves a tenant to a strictly greater generation and retires every
// token of the previous generation.
func (b *Broker) Rotate(tenant string, gen uint64) error {
	return errNotImplemented
}

// Expire retires every active token whose deadline is at or before now.
func (b *Broker) Expire(now uint64) int {
	return 0
}

// Snapshot serializes the live tokens, the replay history and the generations.
func (b *Broker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates the whole snapshot and swaps state only on success.
func (b *Broker) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters.
func (b *Broker) Stats() Stats {
	return Stats{}
}

// TenantInfo returns one tenant's state.
func (b *Broker) TenantInfo(tenant string) (TenantInfo, error) {
	return TenantInfo{}, errNotImplemented
}

// TokenInfo returns one token's state.
func (b *Broker) TokenInfo(tenant string, jti uint64) (TokenInfo, error) {
	return TokenInfo{}, errNotImplemented
}
