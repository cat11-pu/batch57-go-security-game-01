// Package task models the entry cache of a multi-tenant service in which
// suspending a tenant installs a read/write barrier for that tenant,
// quarantines its private entries and withdraws the shared entries it
// publishes to other tenants.
package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrTenantSuspended reports a read or a write aimed at a tenant that is
	// currently suspended; it is returned regardless of whether the key
	// exists, so no value leaks through a rejected call.
	ErrTenantSuspended = errors.New("tenant is suspended")
	// ErrAlreadySuspended reports a suspension request for a tenant that
	// already carries a suspension mark.
	ErrAlreadySuspended = errors.New("tenant is already suspended")
	// ErrResumeConflict reports a resume request that cannot produce a second
	// terminal state for the tenant.
	ErrResumeConflict = errors.New("resume conflicts with the tenant state")
	// ErrSharedSourceInvalid reports a shared entry whose source set is
	// malformed or names an unknown tenant, and a withdrawal naming an
	// unknown source.
	ErrSharedSourceInvalid = errors.New("shared source is invalid")
	// ErrEpochStale reports a write that still carries the mark of a retired
	// tenant generation; nothing is stored for such a write.
	ErrEpochStale = errors.New("write carries a stale tenant epoch")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid guard snapshot")
	// ErrTenantNotFound reports an unknown tenant.
	ErrTenantNotFound = errors.New("tenant not found")
	// ErrKeyNotFound reports a key with no readable entry in the tenant's
	// current generation.
	ErrKeyNotFound = errors.New("key not found")
)

// Tenant states reported by Status.
const (
	TenantStateActive    = "active"
	TenantStateSuspended = "suspended"
)

// Entry states. A private entry is active, then quarantined by a suspension and
// finally retired by a resume; a shared entry is active and then withdrawn once
// one of its sources is suspended or its source calls WithdrawShared.
const (
	EntryStateActive      = "active"
	EntryStateQuarantined = "quarantined"
	EntryStateWithdrawn   = "withdrawn"
)

// Audit actions appended by the guard, plus the rejection action used when a
// request is refused.
const (
	AuditActionSuspend  = "suspend"
	AuditActionResume   = "resume"
	AuditActionWithdraw = "withdraw"
	AuditActionReject   = "reject"
)

// SharedKeyPrefix marks keys that describe a shared entry rather than a private
// entry. A shared key is written as "shared:<source>+<source>...:<key>": every
// listed source must be a known tenant, the writing tenant must be one of the
// sources, and any tenant can read the entry by passing the same key to Get.
const SharedKeyPrefix = "shared:"

// SharedSourceSeparator joins the source tenants inside a shared key.
const SharedSourceSeparator = "+"

// TenantCacheEpoch is the generation counter of one tenant. A tenant starts at
// generation one; Resume advances it and entries stamped with an older
// generation are no longer visible.
type TenantCacheEpoch struct {
	Tenant string
	Epoch  uint64
}

// CacheEntry is one private or shared entry held by the guard.
type CacheEntry struct {
	Key     string
	Owner   string
	Value   string
	Epoch   uint64
	State   string
	Shared  bool
	Sources []string
}

// SuspensionMark is the record left by a successful suspension: the tenant, the
// generation that was suspended and the audit sequence number of the mark.
type SuspensionMark struct {
	Tenant string
	Epoch  uint64
	Seq    uint64
}

// TenantStatus reports one tenant. Private counts every private entry the
// tenant owns (active and quarantined), Quarantined counts the isolated ones
// and Readable counts the entries the tenant can read right now.
type TenantStatus struct {
	Tenant      string
	State       string
	Epoch       uint64
	Private     int
	Quarantined int
	Readable    int
}

// AuditEvent is one audit record. Rejections are recorded with the reject
// action; successful suspensions, resumes and withdrawals use their own action
// and a non-empty Result.
type AuditEvent struct {
	Seq    uint64
	Action string
	Tenant string
	Epoch  uint64
	Result string
}

// Stats summarizes the tenants and entries held by the guard.
type Stats struct {
	Tenants     int
	Active      int
	Suspended   int
	Entries     int
	Readable    int
	Quarantined int
	Withdrawn   int
	Shared      int
}

// TenantCacheSuspensionGuard owns tenant generations, private entries, shared
// entries, suspension marks and the audit trail.
type TenantCacheSuspensionGuard struct {
}

// NewTenantCacheSuspensionGuard creates an empty guard.
func NewTenantCacheSuspensionGuard() *TenantCacheSuspensionGuard {
	return &TenantCacheSuspensionGuard{}
}

// Suspend installs the barrier for a tenant in one atomic step: the tenant is
// marked suspended, its private entries are quarantined and every shared entry
// that lists the tenant as a source is withdrawn.
func (g *TenantCacheSuspensionGuard) Suspend(tenant string) (SuspensionMark, error) {
	return SuspensionMark{}, errNotImplemented
}

// Resume returns a suspended tenant to service under a new generation and
// returns that generation. Entries quarantined by the suspension are retired
// with it, so their keys stay invisible afterwards.
func (g *TenantCacheSuspensionGuard) Resume(tenant string) (uint64, error) {
	return 0, errNotImplemented
}

// Get reads a private entry of the tenant, or a shared entry when the key
// carries the shared prefix. A suspended tenant cannot read anything.
func (g *TenantCacheSuspensionGuard) Get(tenant, key string) (string, error) {
	return "", errNotImplemented
}

// Write stores a private entry of the tenant, or publishes a shared entry when
// the key carries the shared prefix. A suspended tenant cannot write; a key
// whose old entry was quarantined by an earlier suspension is refused as stale.
func (g *TenantCacheSuspensionGuard) Write(tenant, key, value string) error {
	return errNotImplemented
}

// WithdrawShared withdraws every active shared entry published by the source
// tenant and returns how many entries changed state.
func (g *TenantCacheSuspensionGuard) WithdrawShared(sourceTenant string) (int, error) {
	return 0, errNotImplemented
}

// Status reports the state, generation and entry counts of one tenant.
func (g *TenantCacheSuspensionGuard) Status(tenant string) (TenantStatus, error) {
	return TenantStatus{}, errNotImplemented
}

// Snapshot serializes the suspension marks, tenant generations, entry states,
// shared sources, stale key marks and the audit sequence number.
func (g *TenantCacheSuspensionGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with the snapshot content. Suspension marks
// already held by the guard stay in force, so a snapshot taken before a
// suspension never lifts it.
func (g *TenantCacheSuspensionGuard) Restore(data []byte) error {
	return errNotImplemented
}

// AuditEvents returns the audit trail in the order the events were recorded.
func (g *TenantCacheSuspensionGuard) AuditEvents() []AuditEvent {
	return nil
}

// Stats summarizes tenants and entries by state.
func (g *TenantCacheSuspensionGuard) Stats() Stats {
	return Stats{}
}
