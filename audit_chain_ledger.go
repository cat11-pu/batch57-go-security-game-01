package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
)

var (
	ErrInvalidConfig      = errors.New("invalid chain config")
	ErrInvalidEntry       = errors.New("invalid entry payload")
	ErrBatchTooLarge      = errors.New("batch exceeds limit")
	ErrQuotaExceeded      = errors.New("payload quota exceeded")
	ErrCapacityExceeded   = errors.New("record capacity exceeded")
	ErrSequenceOutOfRange = errors.New("sequence out of range")
	ErrStaleSequence      = errors.New("sequence is stale or already compacted")
	ErrStaleRoot          = errors.New("chain root is stale or mismatched")
	ErrChainBroken        = errors.New("hash chain is broken")
	ErrInvalidSnapshot    = errors.New("invalid snapshot")
	ErrStreamMismatch     = errors.New("snapshot belongs to another stream")
)

var errNotImplemented = errors.New("not implemented")

// GenesisHash is the fixed predecessor of the very first record.
const GenesisHash = "b1a1b7b96f04c71c8e9084086258f330a146df537a551a3c93147bd2ae8d2bd1"

// ChainConfig controls the hard limits of an AuditChain.
type ChainConfig struct {
	MaxRecords int
	MaxPayload int64
	MaxEntry   int
	MaxBatch   int
}

// Record is an immutable view of one appended audit record.
type Record struct {
	Seq      uint64
	PrevHash string
	Hash     string
	Payload  []byte
	Size     int
}

// ChainStats is a point-in-time counter view.
type ChainStats struct {
	Appended  uint64
	Batched   uint64
	Compacted uint64
	Restored  uint64
	Rejected  uint64
	Records   int
	Payload   int64
	HeadSeq   uint64
	AnchorSeq uint64
}

// AuditChain is a concurrent append-only audit chain with compaction and snapshots.
type AuditChain struct{}

// NewChain validates cfg and returns an empty chain anchored at the genesis hash.
func NewChain(cfg ChainConfig) (*AuditChain, error) {
	return nil, errNotImplemented
}

// StreamID returns the identity of the stream this chain belongs to.
func (c *AuditChain) StreamID() string {
	return ""
}

// Append appends one payload and returns the created record.
func (c *AuditChain) Append(payload []byte) (Record, error) {
	return Record{}, errNotImplemented
}

// AppendAfter appends only when the caller's view of the head is still current.
func (c *AuditChain) AppendAfter(seq uint64, prevHash string, payload []byte) (Record, error) {
	return Record{}, errNotImplemented
}

// AppendBatch appends every payload atomically: all records or none.
func (c *AuditChain) AppendBatch(payloads [][]byte) ([]Record, error) {
	return nil, errNotImplemented
}

// Compact drops every retained record whose sequence is at or below upto.
func (c *AuditChain) Compact(upto uint64) (int, error) {
	return 0, errNotImplemented
}

// Verify recomputes the retained hash chain from the current anchor.
func (c *AuditChain) Verify() error {
	return errNotImplemented
}

// Snapshot serializes the chain deterministically.
func (c *AuditChain) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot completely and swaps it in only on success.
func (c *AuditChain) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current counters and derived sizes.
func (c *AuditChain) Stats() ChainStats {
	return ChainStats{}
}

// Head returns the current head sequence and hash.
func (c *AuditChain) Head() (uint64, string) {
	return 0, GenesisHash
}

// Tail returns the compaction anchor sequence and hash.
func (c *AuditChain) Tail() (uint64, string) {
	return 0, GenesisHash
}

// RecordAt returns one retained record by sequence.
func (c *AuditChain) RecordAt(seq uint64) (Record, error) {
	return Record{}, errNotImplemented
}

// ComputeHash is the fixed digest function of the chain.
func ComputeHash(seq uint64, prevHash string, payload []byte) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], seq)
	h := sha256.New()
	h.Write(buf[:])
	h.Write([]byte(prevHash))
	h.Write(payload)
	return hex.EncodeToString(h.Sum(nil))
}
