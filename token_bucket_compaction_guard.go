package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"sync"
)

var (
	ErrInvalidConfig       = errors.New("invalid config")
	ErrKeyExists           = errors.New("key already registered")
	ErrKeyUnknown          = errors.New("key is unknown")
	ErrInvalidRequest      = errors.New("invalid request parameters")
	ErrClockRegression     = errors.New("clock moved backwards")
	ErrGenerationStale     = errors.New("bucket generation is stale")
	ErrGenerationExhausted = errors.New("generation space exhausted")
	ErrEpochStale          = errors.New("limiter epoch is stale")
	ErrCapacityExceeded    = errors.New("key capacity exceeded")
	ErrInvalidSnapshot     = errors.New("invalid snapshot")
	ErrEpochExhausted      = errors.New("epoch space exhausted")
)

// RetryNever is the RetryAfter value used when a throttled bucket refills at
// zero rate, so no future tick can satisfy the request.
const RetryNever uint64 = ^uint64(0)

const (
	maxKeys       = 1 << 20
	maxBurst      = 1 << 20
	maxRate       = 1 << 20
	snapshotVer   = 1
	milliPerToken = int64(1000)
)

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

type bucket struct {
	generation  uint64
	burst       int64
	rate        int64
	tokensMilli int64
	lastRefill  uint64
}

type counters struct {
	allowed     uint64
	throttled   uint64
	refunded    uint64
	evicted     uint64
	compactions uint64
	restores    uint64
	rejected    uint64
}

// Limiter is a concurrent per-key token bucket limiter with generation
// tracking, idle trimming and compressed snapshots.
type Limiter struct {
	mu      sync.RWMutex
	cfg     Config
	epoch   uint64
	live    map[string]*bucket
	genHigh map[string]uint64
	counts  counters
}

// NewLimiter validates cfg and returns an empty limiter at epoch one.
func NewLimiter(cfg Config) (*Limiter, error) {
	if cfg.MaxKeys <= 0 || cfg.MaxKeys > maxKeys ||
		cfg.MaxBurst <= 0 || cfg.MaxBurst > maxBurst ||
		cfg.MaxRate < 0 || cfg.MaxRate > maxRate ||
		cfg.IdleTTL == 0 {
		return nil, ErrInvalidConfig
	}
	return &Limiter{
		cfg:     cfg,
		epoch:   1,
		live:    make(map[string]*bucket),
		genHigh: make(map[string]uint64),
	}, nil
}

// Open creates a full bucket for key and returns its handle. Generation numbers
// are strictly increasing per key even after Close or Compact remove a bucket.
func (g *Limiter) Open(key string, burst, rate int64, now uint64) (Handle, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if key == "" || burst <= 0 || burst > g.cfg.MaxBurst ||
		rate < 0 || rate > g.cfg.MaxRate {
		g.reject()
		return Handle{}, ErrInvalidRequest
	}
	if _, ok := g.live[key]; ok {
		g.reject()
		return Handle{}, ErrKeyExists
	}
	if len(g.live) >= g.cfg.MaxKeys {
		g.reject()
		return Handle{}, ErrCapacityExceeded
	}
	if high := g.genHigh[key]; high == math.MaxUint64 {
		g.reject()
		return Handle{}, ErrGenerationExhausted
	}

	generation := g.genHigh[key] + 1
	g.genHigh[key] = generation
	g.live[key] = &bucket{
		generation:  generation,
		burst:       burst,
		rate:        rate,
		tokensMilli: burst * milliPerToken,
		lastRefill:  now,
	}
	return Handle{Key: key, Epoch: g.epoch, Generation: generation}, nil
}

// Lookup returns the current handle for an existing key without moving state.
func (g *Limiter) Lookup(key string) (Handle, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	b, ok := g.live[key]
	if !ok {
		return Handle{}, ErrKeyUnknown
	}
	return Handle{Key: key, Epoch: g.epoch, Generation: b.generation}, nil
}

// Take attempts to consume amount whole tokens.
func (g *Limiter) Take(h Handle, amount int64, now uint64) (Decision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	b, err := g.validBucket(h)
	if err != nil {
		g.reject()
		return Decision{}, err
	}
	if amount <= 0 || amount > b.burst {
		g.reject()
		return Decision{}, ErrInvalidRequest
	}
	if now < b.lastRefill {
		g.reject()
		return Decision{}, ErrClockRegression
	}

	b.refill(now)
	need := amount * milliPerToken
	if b.tokensMilli >= need {
		b.tokensMilli -= need
		inc(&g.counts.allowed)
		return Decision{Allowed: true, Remaining: b.tokensMilli / milliPerToken}, nil
	}

	inc(&g.counts.throttled)
	retry := RetryNever
	if b.rate > 0 {
		missing := need - b.tokensMilli
		retry = uint64((missing + b.rate - 1) / b.rate)
	}
	return Decision{Remaining: b.tokensMilli / milliPerToken, RetryAfter: retry}, nil
}

// Refund returns tokens to a bucket, capped at the current burst capacity.
func (g *Limiter) Refund(h Handle, amount int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	b, err := g.validBucket(h)
	if err != nil {
		g.reject()
		return err
	}
	if amount <= 0 || amount > b.burst {
		g.reject()
		return ErrInvalidRequest
	}

	capMilli := b.burst * milliPerToken
	add := amount * milliPerToken
	if add > capMilli-b.tokensMilli {
		b.tokensMilli = capMilli
	} else {
		b.tokensMilli += add
	}
	inc(&g.counts.refunded)
	return nil
}

// Reconfigure changes burst and rate and advances the bucket generation.
func (g *Limiter) Reconfigure(h Handle, burst, rate int64) (Handle, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	b, err := g.validBucket(h)
	if err != nil {
		g.reject()
		return Handle{}, err
	}
	if burst <= 0 || burst > g.cfg.MaxBurst ||
		rate < 0 || rate > g.cfg.MaxRate {
		g.reject()
		return Handle{}, ErrInvalidRequest
	}
	if b.generation == math.MaxUint64 {
		g.reject()
		return Handle{}, ErrGenerationExhausted
	}

	b.generation++
	b.burst = burst
	b.rate = rate
	if b.tokensMilli > burst*milliPerToken {
		b.tokensMilli = burst * milliPerToken
	}
	g.genHigh[h.Key] = b.generation
	return Handle{Key: h.Key, Epoch: g.epoch, Generation: b.generation}, nil
}

// Close removes the bucket but keeps its generation high-water mark.
func (g *Limiter) Close(h Handle) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	b, err := g.validBucket(h)
	if err != nil {
		g.reject()
		return err
	}
	delete(g.live, h.Key)
	if b.generation > g.genHigh[h.Key] {
		g.genHigh[h.Key] = b.generation
	}
	return nil
}

// Compact evicts buckets that are full at now and idle for at least IdleTTL.
func (g *Limiter) Compact(now uint64) CompactReport {
	g.mu.Lock()
	defer g.mu.Unlock()

	inc(&g.counts.compactions)
	report := CompactReport{Scanned: len(g.live)}
	for key, b := range g.live {
		if now < b.lastRefill {
			continue
		}
		if now-b.lastRefill < g.cfg.IdleTTL {
			continue
		}
		if !b.fullAt(now) {
			continue
		}
		delete(g.live, key)
		inc(&g.counts.evicted)
		report.Evicted++
	}
	report.Remaining = len(g.live)
	return report
}

// Snapshot returns a deterministic, compact encoding of the live state.
func (g *Limiter) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	snap := snapshotWire{
		Version: snapshotVer,
		Epoch:   g.epoch,
		Count:   len(g.live),
		Keys:    make([]snapshotBucketWire, 0, len(g.live)),
		Counters: []uint64{
			g.counts.allowed,
			g.counts.throttled,
			g.counts.refunded,
			g.counts.evicted,
			g.counts.compactions,
			g.counts.restores,
			g.counts.rejected,
		},
	}

	keys := make([]string, 0, len(g.live))
	for key := range g.live {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var base uint64
	if len(keys) > 0 {
		base = g.live[keys[0]].lastRefill
		for _, key := range keys[1:] {
			if t := g.live[key].lastRefill; t < base {
				base = t
			}
		}
	}
	snap.Base = base

	for _, key := range keys {
		b := g.live[key]
		tokens := b.tokensMilli
		snap.Sum += tokens
		snap.Keys = append(snap.Keys, snapshotBucketWire{
			Key:        key,
			Generation: b.generation,
			Burst:      b.burst,
			Rate:       b.rate,
			Deficit:    b.burst*milliPerToken - tokens,
			Offset:     b.lastRefill - base,
		})
	}

	tombKeys := make([]string, 0, len(g.genHigh))
	for key := range g.genHigh {
		if _, ok := g.live[key]; !ok {
			tombKeys = append(tombKeys, key)
		}
	}
	sort.Strings(tombKeys)
	if len(tombKeys) > 0 {
		snap.Tombs = make([]snapshotTombWire, 0, len(tombKeys))
		for _, key := range tombKeys {
			snap.Tombs = append(snap.Tombs, snapshotTombWire{
				Key:        key,
				Generation: g.genHigh[key],
			})
		}
	}

	return json.Marshal(snap)
}

// Restore validates a snapshot in full and swaps it in atomically.
func (g *Limiter) Restore(data []byte) error {
	snap, buckets, high, err := decodeSnapshot(data, g.cfg)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.checkGenerationConflicts(buckets, high); err != nil {
		return err
	}
	baseEpoch := g.epoch
	if snap.Epoch > baseEpoch {
		baseEpoch = snap.Epoch
	}
	if baseEpoch == math.MaxUint64 {
		return ErrEpochExhausted
	}

	g.live = buckets
	g.genHigh = high
	g.epoch = baseEpoch + 1
	g.counts.allowed = maxUint64(g.counts.allowed, snap.Counters[0])
	g.counts.throttled = maxUint64(g.counts.throttled, snap.Counters[1])
	g.counts.refunded = maxUint64(g.counts.refunded, snap.Counters[2])
	g.counts.evicted = maxUint64(g.counts.evicted, snap.Counters[3])
	g.counts.compactions = maxUint64(g.counts.compactions, snap.Counters[4])
	g.counts.restores = maxUint64(g.counts.restores, snap.Counters[5])
	g.counts.rejected = maxUint64(g.counts.rejected, snap.Counters[6])
	inc(&g.counts.restores)
	return nil
}

// Info returns a stored snapshot of one bucket. It never refills.
func (g *Limiter) Info(h Handle) (BucketInfo, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	b, err := g.validBucket(h)
	if err != nil {
		return BucketInfo{}, err
	}
	return BucketInfo{
		Key:         h.Key,
		Epoch:       g.epoch,
		Generation:  b.generation,
		Burst:       b.burst,
		Rate:        b.rate,
		TokensMilli: b.tokensMilli,
		LastRefill:  b.lastRefill,
	}, nil
}

// Stats returns the current counters plus derived live totals.
func (g *Limiter) Stats() Stats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var total int64
	for _, b := range g.live {
		total += b.tokensMilli
	}
	return Stats{
		Keys:        len(g.live),
		TokensMilli: total,
		Allowed:     g.counts.allowed,
		Throttled:   g.counts.throttled,
		Refunded:    g.counts.refunded,
		Evicted:     g.counts.evicted,
		Compactions: g.counts.compactions,
		Restores:    g.counts.restores,
		Rejected:    g.counts.rejected,
	}
}

// Epoch returns the current limiter epoch.
func (g *Limiter) Epoch() uint64 {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.epoch
}

func (g *Limiter) validBucket(h Handle) (*bucket, error) {
	b, ok := g.live[h.Key]
	if !ok {
		return nil, ErrKeyUnknown
	}
	if h.Epoch != g.epoch {
		return nil, ErrEpochStale
	}
	if h.Generation != b.generation {
		return nil, ErrGenerationStale
	}
	return b, nil
}

func (g *Limiter) reject() {
	inc(&g.counts.rejected)
}

func (b *bucket) refill(now uint64) {
	if now > b.lastRefill && b.rate > 0 {
		capMilli := b.burst * milliPerToken
		missing := capMilli - b.tokensMilli
		neededTicks := uint64((missing + b.rate - 1) / b.rate)
		elapsed := now - b.lastRefill
		if elapsed >= neededTicks {
			b.tokensMilli = capMilli
		} else {
			b.tokensMilli += int64(elapsed) * b.rate
		}
	}
	b.lastRefill = now
}

func (b *bucket) fullAt(now uint64) bool {
	capMilli := b.burst * milliPerToken
	if b.tokensMilli >= capMilli {
		return true
	}
	if b.rate == 0 || now <= b.lastRefill {
		return false
	}
	missing := capMilli - b.tokensMilli
	neededTicks := uint64((missing + b.rate - 1) / b.rate)
	return now-b.lastRefill >= neededTicks
}

func inc(v *uint64) {
	if *v < math.MaxUint64 {
		*v++
	}
}

func maxUint64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}

type snapshotWire struct {
	Version  int                  `json:"v"`
	Epoch    uint64               `json:"e"`
	Count    int                  `json:"n"`
	Sum      int64                `json:"sum"`
	Base     uint64               `json:"base"`
	Keys     []snapshotBucketWire `json:"keys"`
	Tombs    []snapshotTombWire   `json:"tombs,omitempty"`
	Counters []uint64             `json:"c"`
}

type snapshotBucketWire struct {
	Key        string `json:"k"`
	Generation uint64 `json:"g"`
	Burst      int64  `json:"b"`
	Rate       int64  `json:"r"`
	Deficit    int64  `json:"d"`
	Offset     uint64 `json:"l"`
}

type snapshotTombWire struct {
	Key        string `json:"k"`
	Generation uint64 `json:"g"`
}

type snapshotDecodeWire struct {
	Version  *int                    `json:"v"`
	Epoch    *uint64                 `json:"e"`
	Count    *int                    `json:"n"`
	Sum      *int64                  `json:"sum"`
	Base     *uint64                 `json:"base"`
	Keys     *[]snapshotBucketDecode `json:"keys"`
	Tombs    []snapshotTombDecode    `json:"tombs"`
	Counters *[]uint64               `json:"c"`
}

type snapshotBucketDecode struct {
	Key        *string `json:"k"`
	Generation *uint64 `json:"g"`
	Burst      *int64  `json:"b"`
	Rate       *int64  `json:"r"`
	Deficit    *int64  `json:"d"`
	Offset     *uint64 `json:"l"`
}

type snapshotTombDecode struct {
	Key        *string `json:"k"`
	Generation *uint64 `json:"g"`
}

func decodeSnapshot(data []byte, cfg Config) (snapshotWire, map[string]*bucket, map[string]uint64, error) {
	var raw snapshotDecodeWire
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return snapshotWire{}, nil, nil, ErrInvalidSnapshot
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return snapshotWire{}, nil, nil, ErrInvalidSnapshot
	}
	if raw.Version == nil || *raw.Version != snapshotVer ||
		raw.Epoch == nil || *raw.Epoch == 0 ||
		raw.Count == nil || raw.Sum == nil || *raw.Sum < 0 ||
		raw.Base == nil || raw.Keys == nil || raw.Counters == nil {
		return snapshotWire{}, nil, nil, ErrInvalidSnapshot
	}
	if *raw.Count < 0 || *raw.Count > cfg.MaxKeys || len(*raw.Counters) != 7 {
		return snapshotWire{}, nil, nil, ErrInvalidSnapshot
	}
	if len(*raw.Keys) != *raw.Count {
		return snapshotWire{}, nil, nil, ErrInvalidSnapshot
	}

	keys := make(map[string]*bucket, len(*raw.Keys))
	high := make(map[string]uint64, len(*raw.Keys)+len(raw.Tombs))
	keyOrder := make([]string, 0, len(*raw.Keys))
	var sum int64

	for _, rec := range *raw.Keys {
		if rec.Key == nil || *rec.Key == "" ||
			rec.Generation == nil || *rec.Generation == 0 ||
			rec.Burst == nil || *rec.Burst <= 0 || *rec.Burst > cfg.MaxBurst ||
			rec.Rate == nil || *rec.Rate < 0 || *rec.Rate > cfg.MaxRate ||
			rec.Deficit == nil || *rec.Deficit < 0 ||
			rec.Offset == nil {
			return snapshotWire{}, nil, nil, ErrInvalidSnapshot
		}
		if _, exists := keys[*rec.Key]; exists {
			return snapshotWire{}, nil, nil, ErrInvalidSnapshot
		}
		if _, exists := high[*rec.Key]; exists {
			return snapshotWire{}, nil, nil, ErrInvalidSnapshot
		}
		if *raw.Base > math.MaxUint64-*rec.Offset {
			return snapshotWire{}, nil, nil, ErrInvalidSnapshot
		}

		capMilli := *rec.Burst * milliPerToken
		if *rec.Deficit > capMilli {
			return snapshotWire{}, nil, nil, ErrInvalidSnapshot
		}
		tokens := capMilli - *rec.Deficit
		if sum > math.MaxInt64-tokens {
			return snapshotWire{}, nil, nil, ErrInvalidSnapshot
		}
		sum += tokens
		keys[*rec.Key] = &bucket{
			generation:  *rec.Generation,
			burst:       *rec.Burst,
			rate:        *rec.Rate,
			tokensMilli: tokens,
			lastRefill:  *raw.Base + *rec.Offset,
		}
		high[*rec.Key] = *rec.Generation
		keyOrder = append(keyOrder, *rec.Key)
	}

	for _, rec := range raw.Tombs {
		if rec.Key == nil || *rec.Key == "" || rec.Generation == nil || *rec.Generation == 0 {
			return snapshotWire{}, nil, nil, ErrInvalidSnapshot
		}
		if _, exists := keys[*rec.Key]; exists {
			return snapshotWire{}, nil, nil, ErrInvalidSnapshot
		}
		if _, exists := high[*rec.Key]; exists {
			return snapshotWire{}, nil, nil, ErrInvalidSnapshot
		}
		high[*rec.Key] = *rec.Generation
	}

	if sum != *raw.Sum {
		return snapshotWire{}, nil, nil, ErrInvalidSnapshot
	}

	snap := snapshotWire{
		Version:  *raw.Version,
		Epoch:    *raw.Epoch,
		Count:    *raw.Count,
		Sum:      *raw.Sum,
		Base:     *raw.Base,
		Counters: *raw.Counters,
	}
	for _, key := range keyOrder {
		b := keys[key]
		snap.Keys = append(snap.Keys, snapshotBucketWire{
			Key:        key,
			Generation: b.generation,
			Burst:      b.burst,
			Rate:       b.rate,
			Deficit:    b.burst*milliPerToken - b.tokensMilli,
			Offset:     b.lastRefill - *raw.Base,
		})
	}
	for _, rec := range raw.Tombs {
		snap.Tombs = append(snap.Tombs, snapshotTombWire{Key: *rec.Key, Generation: *rec.Generation})
	}
	return snap, keys, high, nil
}

func (g *Limiter) checkGenerationConflicts(
	snapshotBuckets map[string]*bucket,
	snapshotHigh map[string]uint64,
) error {
	for key, expected := range g.genHigh {
		actual, present := snapshotHigh[key]
		if !present || expected > actual {
			return ErrGenerationStale
		}
		if expected == actual && g.live[key] == nil {
			if _, resurrected := snapshotBuckets[key]; resurrected {
				return ErrGenerationStale
			}
		}
	}
	return nil
}
