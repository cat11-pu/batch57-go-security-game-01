// Package task implements an event-sourced ledger projection: an append-only
// per-stream event log, an idempotent keyed projection, a global position
// sequence, and prefix truncation backed by validated snapshots.
package task

import "errors"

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

var errNotImplemented = errors.New("not implemented")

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
type Log struct{}

// NewLog validates cfg and returns an empty log.
func NewLog(cfg Config) (*Log, error) {
	return &Log{}, nil
}

// RegisterStream creates a stream with a positive quota that may not exceed
// the configured per-stream quota ceiling.
func (l *Log) RegisterStream(name string, quota int64) error {
	return errNotImplemented
}

// Append applies one event at the next sequence slot of the stream. The key is
// the idempotency token: it may be used once per stream and is remembered even
// after truncation. A duplicate key, a stale sequence, a gap, a non-positive
// or oversized amount, a full entry table and a projection that would leave
// [0, quota] are all rejected without touching the projection.
func (l *Log) Append(stream string, seq uint64, key string, amount int64) (Receipt, error) {
	return Receipt{}, errNotImplemented
}

// Projection returns the derived view of one stream. Applied always equals
// LastSeq because the dedupe index is never garbage collected.
func (l *Log) Projection(stream string) (Projection, error) {
	return Projection{}, errNotImplemented
}

// StreamInfo returns one stream's quota, baseline and retained-event view.
func (l *Log) StreamInfo(name string) (StreamInfo, error) {
	return StreamInfo{}, errNotImplemented
}

// Event returns one retained event. Events at or below the truncation
// watermark are reported as truncated, never as unknown.
func (l *Log) Event(stream string, seq uint64) (EventInfo, error) {
	return EventInfo{}, errNotImplemented
}

// Truncate folds every retained event at or below through into the stream
// baseline and publishes a snapshot under root. The cutoff must strictly
// advance, the root must strictly exceed every root seen by this log, and the
// dedupe index survives so delayed replays of dropped events are still
// rejected.
func (l *Log) Truncate(stream string, root, through uint64) (Truncation, error) {
	return Truncation{}, errNotImplemented
}

// Snapshot serializes the whole state deterministically.
func (l *Log) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot into fresh state and swaps it in only after
// every check passed. The snapshot frontier may only advance: an equal or
// lower root is stale, and a snapshot that drops a live stream, regresses a
// stream's sequence, truncation watermark or root, forgets a live dedupe key
// or lowers the global position is rejected without touching the log.
func (l *Log) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters.
func (l *Log) Stats() Stats {
	return Stats{}
}
