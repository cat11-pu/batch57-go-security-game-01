package task

import "errors"

var (
	ErrInvalidConfig    = errors.New("invalid config")
	ErrKeyExists        = errors.New("key already registered")
	ErrKeyUnknown       = errors.New("key is unknown")
	ErrInvalidRequest   = errors.New("invalid request parameters")
	ErrClockRegression  = errors.New("clock moved backwards")
	ErrGenerationStale  = errors.New("bucket generation is stale")
	ErrEpochStale       = errors.New("limiter epoch is stale")
	ErrCapacityExceeded = errors.New("key capacity exceeded")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
	ErrEpochExhausted   = errors.New("epoch space exhausted")
)

var errNotImplemented = errors.New("not implemented")

// RetryNever is the RetryAfter value used when a throttled bucket refills at
// zero rate, so no future tick can satisfy the request.
const RetryNever uint64 = ^uint64(0)

// Config bounds every bucket the Limiter will accept. MaxRate may be zero,
// which only permits zero-rate buckets; every other field must be positive.
type Config struct {
	MaxKeys  int
	MaxBurst int64
	MaxRate  int64
	IdleTTL  uint64
}

// Stats is a coherent point-in-time view. Keys and TokensMilli are derived
// from live buckets; the remaining fields are monotonic counters.
type Stats struct {
	Keys        int
	TokensMilli int64
	Allowed     uint64
	Throttled   uint64
	Refunded    uint64
	Evicted     uint64
	Compactions uint64
	Restores    uint64
	Rejected    uint64
}

// Handle is the capability for one bucket incarnation. It is invalidated by a
// reconfigure, by eviction plus recreation, by close plus recreation, and by
// any successful snapshot restore.
type Handle struct {
	Key        string
	Epoch      uint64
	Generation uint64
}

// Decision is the outcome of a token request. RetryAfter is expressed in ticks
// and is only meaningful when Allowed is false.
type Decision struct {
	Allowed    bool
	Remaining  int64
	RetryAfter uint64
}

// BucketInfo is a non-refilling view of one bucket incarnation.
type BucketInfo struct {
	Key         string
	Epoch       uint64
	Generation  uint64
	Burst       int64
	Rate        int64
	TokensMilli int64
	LastRefill  uint64
}

// CompactReport summarizes one trimming pass.
type CompactReport struct {
	Scanned   int
	Evicted   int
	Remaining int
}

// Limiter is a concurrent per-key token bucket limiter with generation
// tracking, idle trimming and compressed snapshots.
type Limiter struct{}

// NewLimiter validates cfg and returns an empty limiter at epoch one.
func NewLimiter(cfg Config) (*Limiter, error) {
	return nil, errNotImplemented
}

// Open creates a full bucket for key and returns its handle. Generation numbers
// are strictly increasing per key even after Close or Compact remove a bucket.
func (g *Limiter) Open(key string, burst, rate int64, now uint64) (Handle, error) {
	return Handle{}, errNotImplemented
}

// Lookup returns the current handle for an existing key without moving state.
func (g *Limiter) Lookup(key string) (Handle, error) {
	return Handle{}, errNotImplemented
}

// Take attempts to consume amount whole tokens.
func (g *Limiter) Take(h Handle, amount int64, now uint64) (Decision, error) {
	return Decision{}, errNotImplemented
}

// Refund returns tokens to a bucket, capped at the current burst capacity.
func (g *Limiter) Refund(h Handle, amount int64) error {
	return errNotImplemented
}

// Reconfigure changes burst and rate and advances the bucket generation.
func (g *Limiter) Reconfigure(h Handle, burst, rate int64) (Handle, error) {
	return Handle{}, errNotImplemented
}

// Close removes the bucket but keeps its generation high-water mark.
func (g *Limiter) Close(h Handle) error {
	return errNotImplemented
}

// Compact evicts buckets that are full at now and idle for at least IdleTTL.
func (g *Limiter) Compact(now uint64) CompactReport {
	return CompactReport{}
}

// Snapshot returns a deterministic, compact encoding of the live state.
func (g *Limiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot in full and swaps it in atomically.
func (g *Limiter) Restore(data []byte) error {
	return errNotImplemented
}

// Info returns a stored snapshot of one bucket. It never refills.
func (g *Limiter) Info(h Handle) (BucketInfo, error) {
	return BucketInfo{}, errNotImplemented
}

// Stats returns the current counters plus derived live totals.
func (g *Limiter) Stats() Stats {
	return Stats{}
}

// Epoch returns the current limiter epoch.
func (g *Limiter) Epoch() uint64 {
	return 0
}
