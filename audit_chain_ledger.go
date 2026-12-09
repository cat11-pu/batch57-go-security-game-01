package task

import (
	"bytes"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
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

const SnapshotVersion = 1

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

type snapshotRecordDoc struct {
	Seq      uint64 `json:"seq"`
	PrevHash string `json:"prev_hash"`
	Hash     string `json:"hash"`
	Payload  []byte `json:"payload"`
}

type snapshotDoc struct {
	Version    int                 `json:"version"`
	Stream     string              `json:"stream"`
	Config     ChainConfig         `json:"config"`
	AnchorSeq  uint64              `json:"anchor_seq"`
	AnchorHash string              `json:"anchor_hash"`
	HeadSeq    uint64              `json:"head_seq"`
	HeadHash   string              `json:"head_hash"`
	Used       int64               `json:"used"`
	Records    []snapshotRecordDoc `json:"records"`
}

// AuditChain is a concurrent append-only audit chain with compaction and snapshots.
type AuditChain struct {
	mu sync.RWMutex

	cfg         ChainConfig
	streamID    string
	streamBound bool

	anchorSeq   uint64
	anchorHash  string
	headSeq     uint64
	headHash    string
	records     []Record
	payloadUsed int64

	appended uint64
	batches  uint64
	restored uint64
	rejected uint64
}

// NewChain validates cfg and returns an empty chain anchored at the genesis hash.
func NewChain(cfg ChainConfig) (*AuditChain, error) {
	if !configValid(cfg) {
		return nil, ErrInvalidConfig
	}

	streamRaw := make([]byte, 16)
	if _, err := crand.Read(streamRaw); err != nil {
		return nil, fmt.Errorf("%w: generate stream identity: %v", ErrInvalidConfig, err)
	}

	return &AuditChain{
		cfg:        cfg,
		streamID:   "audit-stream-" + hex.EncodeToString(streamRaw),
		anchorHash: GenesisHash,
		headHash:   GenesisHash,
	}, nil
}

// StreamID returns the identity of the stream this chain belongs to.
func (c *AuditChain) StreamID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.streamID
}

// Append appends one payload and returns the created record.
func (c *AuditChain) Append(payload []byte) (Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.appendLocked(payload)
}

// AppendAfter appends only when the caller's view of the head is still current.
func (c *AuditChain) AppendAfter(seq uint64, prevHash string, payload []byte) (Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if seq > c.headSeq {
		c.rejected++
		return Record{}, ErrSequenceOutOfRange
	}
	if seq < c.headSeq {
		c.rejected++
		return Record{}, ErrStaleSequence
	}
	if prevHash != c.headHash {
		c.rejected++
		return Record{}, ErrStaleRoot
	}

	return c.appendLocked(payload)
}

// AppendBatch appends every payload atomically: all records or none.
func (c *AuditChain) AppendBatch(payloads [][]byte) ([]Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(payloads) == 0 || len(payloads) > c.cfg.MaxBatch {
		c.rejected++
		return nil, ErrBatchTooLarge
	}

	batchBytes := int64(0)
	for _, payload := range payloads {
		if !payloadValid(payload, c.cfg.MaxEntry) {
			c.rejected++
			return nil, ErrInvalidEntry
		}
		batchBytes += int64(len(payload))
	}

	if len(c.records)+len(payloads) > c.cfg.MaxRecords {
		c.rejected++
		return nil, ErrCapacityExceeded
	}
	if c.payloadUsed+batchBytes > c.cfg.MaxPayload {
		c.rejected++
		return nil, ErrQuotaExceeded
	}

	created := make([]Record, 0, len(payloads))
	previousHash := c.headHash
	nextSeq := c.headSeq
	for _, payload := range payloads {
		payloadCopy := clonePayload(payload)
		nextSeq++
		record := Record{
			Seq:      nextSeq,
			PrevHash: previousHash,
			Hash:     ComputeHash(nextSeq, previousHash, payloadCopy),
			Payload:  payloadCopy,
			Size:     len(payloadCopy),
		}
		c.records = append(c.records, record)
		c.payloadUsed += int64(len(payloadCopy))
		created = append(created, cloneRecord(record))
		previousHash = record.Hash
	}

	c.headSeq = nextSeq
	c.headHash = previousHash
	c.appended += uint64(len(payloads))
	c.batches++
	c.streamBound = true
	return created, nil
}

// Compact drops every retained record whose sequence is at or below upto.
func (c *AuditChain) Compact(upto uint64) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if upto > c.headSeq {
		return 0, ErrSequenceOutOfRange
	}
	if upto <= c.anchorSeq {
		return 0, ErrStaleSequence
	}

	removed := int(upto - c.anchorSeq)
	if removed <= 0 || removed > len(c.records) {
		return 0, ErrChainBroken
	}

	anchorRecord := c.records[removed-1]
	kept := make([]Record, len(c.records)-removed)
	copy(kept, c.records[removed:])

	c.records = kept
	c.anchorSeq = upto
	c.anchorHash = anchorRecord.Hash
	c.payloadUsed = sumPayloadSizes(c.records)
	return removed, nil
}

// Verify recomputes the retained hash chain from the current anchor.
func (c *AuditChain) Verify() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.verifyLocked()
}

// Snapshot serializes the chain deterministically.
func (c *AuditChain) Snapshot() ([]byte, error) {
	c.mu.RLock()
	doc := snapshotDoc{
		Version:    SnapshotVersion,
		Stream:     c.streamID,
		Config:     c.cfg,
		AnchorSeq:  c.anchorSeq,
		AnchorHash: c.anchorHash,
		HeadSeq:    c.headSeq,
		HeadHash:   c.headHash,
		Used:       c.payloadUsed,
		Records:    make([]snapshotRecordDoc, len(c.records)),
	}
	for i, record := range c.records {
		doc.Records[i] = snapshotRecordDoc{
			Seq:      record.Seq,
			PrevHash: record.PrevHash,
			Hash:     record.Hash,
			Payload:  record.Payload,
		}
	}
	c.mu.RUnlock()

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal audit snapshot: %w", err)
	}
	return data, nil
}

// Restore validates a snapshot completely and swaps it in only on success.
func (c *AuditChain) Restore(data []byte) error {
	doc, records, err := decodeValidSnapshot(data)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.streamBound {
		if doc.Config != c.cfg {
			return ErrInvalidSnapshot
		}
		c.installSnapshotLocked(doc, records)
		c.restored++
		return nil
	}

	if doc.Stream != c.streamID {
		return ErrStreamMismatch
	}
	if doc.Config != c.cfg {
		return ErrInvalidSnapshot
	}
	if err := c.checkSnapshotCompatibilityLocked(doc); err != nil {
		return err
	}

	c.installSnapshotLocked(doc, records)
	c.restored++
	return nil
}

// Stats returns the current counters and derived sizes.
func (c *AuditChain) Stats() ChainStats {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return ChainStats{
		Appended:  c.appended,
		Batched:   c.batches,
		Compacted: c.anchorSeq,
		Restored:  c.restored,
		Rejected:  c.rejected,
		Records:   len(c.records),
		Payload:   c.payloadUsed,
		HeadSeq:   c.headSeq,
		AnchorSeq: c.anchorSeq,
	}
}

// Head returns the current head sequence and hash.
func (c *AuditChain) Head() (uint64, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.headSeq, c.headHash
}

// Tail returns the compaction anchor sequence and hash.
func (c *AuditChain) Tail() (uint64, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.anchorSeq, c.anchorHash
}

// RecordAt returns one retained record by sequence.
func (c *AuditChain) RecordAt(seq uint64) (Record, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.recordAtLocked(seq)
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

func (c *AuditChain) appendLocked(payload []byte) (Record, error) {
	if !payloadValid(payload, c.cfg.MaxEntry) {
		c.rejected++
		return Record{}, ErrInvalidEntry
	}
	if len(c.records) >= c.cfg.MaxRecords {
		c.rejected++
		return Record{}, ErrCapacityExceeded
	}

	payloadSize := int64(len(payload))
	if c.payloadUsed+payloadSize > c.cfg.MaxPayload {
		c.rejected++
		return Record{}, ErrQuotaExceeded
	}

	payloadCopy := clonePayload(payload)
	seq := c.headSeq + 1
	record := Record{
		Seq:      seq,
		PrevHash: c.headHash,
		Hash:     ComputeHash(seq, c.headHash, payloadCopy),
		Payload:  payloadCopy,
		Size:     len(payloadCopy),
	}

	c.records = append(c.records, record)
	c.headSeq = seq
	c.headHash = record.Hash
	c.payloadUsed += payloadSize
	c.appended++
	c.streamBound = true
	return cloneRecord(record), nil
}

func (c *AuditChain) recordAtLocked(seq uint64) (Record, error) {
	if seq == 0 || seq > c.headSeq {
		return Record{}, ErrSequenceOutOfRange
	}
	if seq <= c.anchorSeq {
		return Record{}, ErrStaleSequence
	}

	index := int(seq - c.anchorSeq - 1)
	if index < 0 || index >= len(c.records) {
		return Record{}, ErrSequenceOutOfRange
	}
	return cloneRecord(c.records[index]), nil
}

func (c *AuditChain) verifyLocked() error {
	if c.headSeq < c.anchorSeq || len(c.records) != int(c.headSeq-c.anchorSeq) {
		return ErrChainBroken
	}
	if c.anchorSeq == 0 && c.anchorHash != GenesisHash {
		return ErrChainBroken
	}

	previousHash := c.anchorHash
	var payloadTotal int64
	for i, record := range c.records {
		wantSeq := c.anchorSeq + uint64(i) + 1
		if record.Seq != wantSeq || record.PrevHash != previousHash || record.Size != len(record.Payload) {
			return ErrChainBroken
		}
		if record.Hash != ComputeHash(record.Seq, record.PrevHash, record.Payload) {
			return ErrChainBroken
		}
		payloadTotal += int64(len(record.Payload))
		previousHash = record.Hash
	}

	if previousHash != c.headHash || c.headSeq != c.anchorSeq+uint64(len(c.records)) {
		return ErrChainBroken
	}
	if payloadTotal != c.payloadUsed || c.payloadUsed < 0 ||
		c.payloadUsed > c.cfg.MaxPayload || len(c.records) > c.cfg.MaxRecords {
		return ErrChainBroken
	}
	return nil
}

func (c *AuditChain) checkSnapshotCompatibilityLocked(doc *snapshotDoc) error {
	if doc.HeadSeq < c.headSeq || doc.AnchorSeq < c.anchorSeq {
		return ErrStaleSequence
	}
	if c.headSeq <= doc.AnchorSeq || c.headSeq > doc.HeadSeq {
		return ErrStaleRoot
	}

	headIndex := int(c.headSeq - doc.AnchorSeq - 1)
	if headIndex < 0 || headIndex >= len(doc.Records) {
		return ErrStaleRoot
	}
	if doc.Records[headIndex].Seq != c.headSeq || doc.Records[headIndex].Hash != c.headHash {
		return ErrStaleRoot
	}

	startSeq := c.anchorSeq + 1
	if doc.AnchorSeq+1 > startSeq {
		startSeq = doc.AnchorSeq + 1
	}
	endSeq := c.headSeq
	if doc.HeadSeq < endSeq {
		endSeq = doc.HeadSeq
	}

	for seq := startSeq; seq <= endSeq; seq++ {
		liveRecord, err := c.recordAtLocked(seq)
		if err != nil {
			return ErrStaleRoot
		}
		docRecord := doc.Records[int(seq-doc.AnchorSeq-1)]
		if docRecord.Seq != seq ||
			docRecord.PrevHash != liveRecord.PrevHash ||
			docRecord.Hash != liveRecord.Hash ||
			!bytes.Equal(docRecord.Payload, liveRecord.Payload) {
			return ErrStaleRoot
		}
	}

	if doc.AnchorSeq == c.anchorSeq && doc.AnchorHash != c.anchorHash {
		return ErrStaleRoot
	}
	return nil
}

func (c *AuditChain) installSnapshotLocked(doc *snapshotDoc, records []Record) {
	c.streamID = doc.Stream
	c.streamBound = true
	c.cfg = doc.Config
	c.anchorSeq = doc.AnchorSeq
	c.anchorHash = doc.AnchorHash
	c.headSeq = doc.HeadSeq
	c.headHash = doc.HeadHash
	c.records = records
	c.payloadUsed = doc.Used
	c.appended = doc.HeadSeq
}

func decodeValidSnapshot(data []byte) (*snapshotDoc, []Record, error) {
	var doc snapshotDoc
	if len(data) == 0 {
		return nil, nil, ErrInvalidSnapshot
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, nil, ErrInvalidSnapshot
	}

	if doc.Version != SnapshotVersion || doc.Stream == "" || !configValid(doc.Config) {
		return nil, nil, ErrInvalidSnapshot
	}
	if doc.AnchorSeq > doc.HeadSeq || !validDigest(doc.AnchorHash) || !validDigest(doc.HeadHash) {
		return nil, nil, ErrInvalidSnapshot
	}
	if doc.Used < 0 || doc.Used > doc.Config.MaxPayload {
		return nil, nil, ErrInvalidSnapshot
	}
	if len(doc.Records) != int(doc.HeadSeq-doc.AnchorSeq) {
		return nil, nil, ErrInvalidSnapshot
	}
	if doc.AnchorSeq == 0 && doc.AnchorHash != GenesisHash {
		return nil, nil, ErrInvalidSnapshot
	}
	if len(doc.Records) > doc.Config.MaxRecords {
		return nil, nil, ErrInvalidSnapshot
	}

	records := make([]Record, len(doc.Records))
	previousHash := doc.AnchorHash
	var payloadUsed int64
	for i, item := range doc.Records {
		wantSeq := doc.AnchorSeq + uint64(i) + 1
		if item.Seq != wantSeq {
			return nil, nil, ErrInvalidSnapshot
		}
		if !payloadValid(item.Payload, doc.Config.MaxEntry) {
			return nil, nil, ErrInvalidSnapshot
		}
		if item.PrevHash != previousHash {
			return nil, nil, ErrChainBroken
		}
		computedHash := ComputeHash(item.Seq, item.PrevHash, item.Payload)
		if item.Hash != computedHash {
			return nil, nil, ErrChainBroken
		}

		payloadCopy := clonePayload(item.Payload)
		records[i] = Record{
			Seq:      item.Seq,
			PrevHash: item.PrevHash,
			Hash:     item.Hash,
			Payload:  payloadCopy,
			Size:     len(payloadCopy),
		}
		payloadUsed += int64(len(payloadCopy))
		previousHash = item.Hash
	}

	if payloadUsed != doc.Used {
		return nil, nil, ErrInvalidSnapshot
	}
	if previousHash != doc.HeadHash {
		return nil, nil, ErrChainBroken
	}
	return &doc, records, nil
}

func configValid(cfg ChainConfig) bool {
	return cfg.MaxRecords > 0 && cfg.MaxPayload > 0 && cfg.MaxEntry > 0 && cfg.MaxBatch > 0
}

func payloadValid(payload []byte, maxEntry int) bool {
	return len(payload) > 0 && len(payload) <= maxEntry
}

func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func clonePayload(payload []byte) []byte {
	if payload == nil {
		return nil
	}
	cloned := make([]byte, len(payload))
	copy(cloned, payload)
	return cloned
}

func cloneRecord(record Record) Record {
	record.Payload = clonePayload(record.Payload)
	return record
}

func sumPayloadSizes(records []Record) int64 {
	var total int64
	for _, record := range records {
		total += int64(len(record.Payload))
	}
	return total
}
