// Package task implements an event-sourced ledger projection: an append-only
// per-stream event log, an idempotent keyed projection, a global position
// sequence, and prefix truncation backed by validated snapshots.
package task

import (
	"errors"
	"sync"
)

var (
	ErrInvalidConfig     = errors.New("invalid config")
	ErrStreamExists      = errors.New("stream already exists")
	ErrStreamUnknown     = errors.New("stream is unknown")
	ErrInvalidEvent      = errors.New("invalid event")
	ErrDuplicateEvent    = errors.New("event key was already applied")
	ErrOutOfOrder        = errors.New("event sequence is stale")
	ErrSequenceGap       = errors.New("event sequence has a gap")
	ErrQuotaExceeded     = errors.New("stream quota exceeded")
	ErrCapacityExceeded  = errors.New("entry capacity exceeded")
	ErrEventUnknown      = errors.New("event is unknown")
	ErrEventTruncated    = errors.New("event was truncated")
	ErrSnapshotRootReuse = errors.New("snapshot root is stale or reused")
	ErrSnapshotRollback  = errors.New("snapshot would roll back the log")
	ErrStaleCutoff       = errors.New("truncation cutoff does not advance")
	ErrInvalidSnapshot   = errors.New("invalid snapshot")
)

// Config holds the hard limits of a Log.
type Config struct {
	MaxStreams int   `json:"max_streams"`
	MaxEntries int   `json:"max_entries"`
	MaxQuota   int64 `json:"max_quota"`
	MaxAmount  int64 `json:"max_amount"`
}

// Receipt is returned for one accepted event.
type Receipt struct {
	Stream   string
	Seq      uint64
	Position uint64
	Balance  int64
}

// Projection is a point-in-time view of one stream's projected state.
type Projection struct {
	Stream  string
	Balance int64
	LastSeq uint64
	Applied int
	Entries int
	Through uint64
	Root    uint64
}

// StreamInfo is a read-only view of one stream.
type StreamInfo struct {
	Name    string
	Quota   int64
	Balance int64
	Base    int64
	LastSeq uint64
	Through uint64
	Root    uint64
	Entries int
	Applied int
}

// EventInfo is a read-only view of one retained event.
type EventInfo struct {
	Stream   string
	Seq      uint64
	Key      string
	Amount   int64
	Position uint64
}

// Truncation is returned for one accepted snapshot truncation.
type Truncation struct {
	Stream  string
	Root    uint64
	Through uint64
	Dropped int
	Entries int
}

// Stats is a point-in-time counter view. It is copied, never shared.
type Stats struct {
	Streams      int
	Entries      int
	LastPosition uint64
	Accepted     uint64
	Rejected     uint64
	Duplicates   uint64
	OutOfOrder   uint64
	Gaps         uint64
	Truncations  uint64
	MaxRoot      uint64
}

// Log is a concurrent event log plus idempotent projection state machine.
type Log struct {
	mu    sync.RWMutex
	cfg   Config
	state *logState
}
