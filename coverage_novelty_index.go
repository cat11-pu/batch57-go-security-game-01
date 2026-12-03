package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrEmptyEdges reports a report batch that carries no edge at all.
	ErrEmptyEdges = errors.New("edge list is empty")
	// ErrDuplicateEdge reports the same edge appearing twice in one batch.
	ErrDuplicateEdge = errors.New("duplicate edge in batch")
	// ErrSeedNotFound reports a blank seed identifier that cannot be
	// registered on a report.
	ErrSeedNotFound = errors.New("seed not found")
	// ErrStaleGeneration reports a report from a seed that belongs to an
	// older generation than the current one.
	ErrStaleGeneration = errors.New("report belongs to a stale generation")
	// ErrResetBusy reports a report or restore that arrives while a reset is
	// still in progress.
	ErrResetBusy = errors.New("coverage reset is in progress")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid coverage snapshot")
)

// BucketSeparator ends the edge prefix used to group edges into buckets.
const BucketSeparator = '/'

// NoveltyResult is the outcome of one accepted report batch.
type NoveltyResult struct {
	SeedID string
	Novel  int
	Seen   int
}

// Bucket holds the seen and first-hit counts of every covered edge that shares
// one prefix. The key is the text before the first BucketSeparator, or the
// whole edge when no separator occurs.
type Bucket struct {
	Key   string
	Seen  int
	Novel int
}

// EdgeRecord is one covered edge and the number of times it was reported.
type EdgeRecord struct {
	Edge string
	Hits int
}

// SeedRecord is one seed and the number of first hits it produced in the
// generation it was registered in.
type SeedRecord struct {
	SeedID     string
	Generation uint64
	Novel      int
}

// Snapshot is a complete, detached copy of an index: the covered edges with
// their hit counts, the seed records, the total seen count and the current
// generation.
type Snapshot struct {
	Generation uint64
	Edges      []EdgeRecord
	Seeds      []SeedRecord
	SeenCount  int
}

// Stats summarizes one index at its current generation.
type Stats struct {
	Seeds      int
	Edges      int
	Novel      int
	Seen       int
	Generation uint64
}

// CoverageNoveltyIndex tracks coverage edges across seeds of one scan
// generation, decides which edge was hit for the first time, and keeps the
// seen counters of repeated hits. The zero value is not usable; construct it
// with NewCoverageNoveltyIndex.
type CoverageNoveltyIndex struct {
	mu         sync.Mutex
	edges      map[string]int
	seeds      map[string]seedState
	seenCount  int
	generation uint64
	resetting  bool
}

// seedState is the internal record of one seed: the generation it was
// registered in and the first hits it produced in that generation.
type seedState struct {
	generation uint64
	novel      int
}

// NewCoverageNoveltyIndex creates an empty index at generation zero.
func NewCoverageNoveltyIndex() *CoverageNoveltyIndex {
	return &CoverageNoveltyIndex{
		edges: make(map[string]int),
		seeds: make(map[string]seedState),
	}
}

// Record accepts one batch of edges hit by one seed. Edges that have never
// been covered in the current generation count as novel; repeated edges only
// raise the seen counters. The result reports the novel and seen parts of this
// batch. A blank seed identifier is rejected with ErrSeedNotFound; a non-blank
// seed is registered by its first accepted report of the current generation.
func (c *CoverageNoveltyIndex) Record(seedID string, edges []string) (NoveltyResult, error) {
	if seedID == "" {
		return NoveltyResult{}, ErrSeedNotFound
	}
	if len(edges) == 0 {
		return NoveltyResult{}, ErrEmptyEdges
	}
	seen := make(map[string]struct{}, len(edges))
	for _, edge := range edges {
		if _, dup := seen[edge]; dup {
			return NoveltyResult{}, ErrDuplicateEdge
		}
		seen[edge] = struct{}{}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resetting {
		return NoveltyResult{}, ErrResetBusy
	}
	seed, registered := c.seeds[seedID]
	if registered && seed.generation != c.generation {
		return NoveltyResult{}, ErrStaleGeneration
	}
	if !registered {
		seed = seedState{generation: c.generation}
	}
	res := NoveltyResult{SeedID: seedID}
	for _, edge := range edges {
		if _, ok := c.edges[edge]; ok {
			c.edges[edge]++
			res.Seen++
		} else {
			c.edges[edge] = 1
			seed.novel++
			res.Novel++
		}
	}
	c.seenCount += len(edges)
	c.seeds[seedID] = seed
	return res, nil
}

// Seen reports whether the edge is part of the coverage set of the current
// generation.
func (c *CoverageNoveltyIndex) Seen(edge string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.edges[edge]
	return ok
}

// Novelty reports the first-hit count of a seed in the current generation.
// Seeds of an older generation and unknown seeds report zero.
func (c *CoverageNoveltyIndex) Novelty(seedID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	seed, ok := c.seeds[seedID]
	if !ok || seed.generation != c.generation {
		return 0
	}
	return seed.novel
}

// Reset clears the coverage set, advances the generation and returns the new
// generation number. It never leaves a partially cleared index behind.
func (c *CoverageNoveltyIndex) Reset() (uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resetting = true
	c.edges = make(map[string]int)
	c.seenCount = 0
	c.generation++
	c.resetting = false
	return c.generation, nil
}

// Generation reports the current generation number.
func (c *CoverageNoveltyIndex) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// Seeds returns the identifiers of seeds registered in the current
// generation, sorted ascending.
func (c *CoverageNoveltyIndex) Seeds() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	seeds := make([]string, 0, len(c.seeds))
	for id, seed := range c.seeds {
		if seed.generation == c.generation {
			seeds = append(seeds, id)
		}
	}
	sort.Strings(seeds)
	return seeds
}

// SeenCount reports how many edge occurrences the current generation has
// accepted, including first hits and repeated hits.
func (c *CoverageNoveltyIndex) SeenCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seenCount
}

// Buckets returns per-prefix seen and first-hit counts, sorted by prefix.
func (c *CoverageNoveltyIndex) Buckets() []Bucket {
	c.mu.Lock()
	defer c.mu.Unlock()
	grouped := make(map[string]*Bucket)
	for edge, hits := range c.edges {
		key := edge
		if i := strings.IndexByte(edge, BucketSeparator); i >= 0 {
			key = edge[:i]
		}
		bucket, ok := grouped[key]
		if !ok {
			bucket = &Bucket{Key: key}
			grouped[key] = bucket
		}
		bucket.Seen += hits
		bucket.Novel++
	}
	buckets := make([]Bucket, 0, len(grouped))
	for _, bucket := range grouped {
		buckets = append(buckets, *bucket)
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].Key < buckets[j].Key })
	return buckets
}

// Active reports how many seeds are registered in the current generation.
func (c *CoverageNoveltyIndex) Active() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	active := 0
	for _, seed := range c.seeds {
		if seed.generation == c.generation {
			active++
		}
	}
	return active
}

// Validate checks that the first-hit total, the seen counters and the size of
// the coverage set agree, and that no seed record dangles outside the current
// generation range.
func (c *CoverageNoveltyIndex) Validate() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.validateLocked()
}

func (c *CoverageNoveltyIndex) validateLocked() error {
	hits := 0
	for edge, count := range c.edges {
		if edge == "" {
			return errors.New("coverage set holds a blank edge")
		}
		if count < 1 {
			return errors.New("coverage set holds an edge without hits")
		}
		hits += count
	}
	if hits != c.seenCount {
		return errors.New("seen count disagrees with the coverage set")
	}
	novel := 0
	for id, seed := range c.seeds {
		if id == "" {
			return errors.New("a blank seed is registered")
		}
		if seed.generation > c.generation {
			return errors.New("a seed record belongs to a future generation")
		}
		if seed.novel < 0 {
			return errors.New("a seed record holds a negative first-hit count")
		}
		if seed.generation == c.generation {
			novel += seed.novel
		}
	}
	if novel != len(c.edges) {
		return errors.New("first-hit total disagrees with the coverage set size")
	}
	return nil
}

// Snapshot returns a detached copy of the coverage set, seed records, seen
// counters and generation.
func (c *CoverageNoveltyIndex) Snapshot() (Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	snap := Snapshot{
		Generation: c.generation,
		Edges:      make([]EdgeRecord, 0, len(c.edges)),
		Seeds:      make([]SeedRecord, 0, len(c.seeds)),
		SeenCount:  c.seenCount,
	}
	for edge, hits := range c.edges {
		snap.Edges = append(snap.Edges, EdgeRecord{Edge: edge, Hits: hits})
	}
	sort.Slice(snap.Edges, func(i, j int) bool { return snap.Edges[i].Edge < snap.Edges[j].Edge })
	for id, seed := range c.seeds {
		snap.Seeds = append(snap.Seeds, SeedRecord{SeedID: id, Generation: seed.generation, Novel: seed.novel})
	}
	sort.Slice(snap.Seeds, func(i, j int) bool { return snap.Seeds[i].SeedID < snap.Seeds[j].SeedID })
	return snap, nil
}

// Restore replaces the index state with the snapshot content. The snapshot is
// validated before anything is installed, so a rejected snapshot leaves the
// index unchanged. Restoring the same snapshot twice is idempotent.
func (c *CoverageNoveltyIndex) Restore(s Snapshot) error {
	edges := make(map[string]int, len(s.Edges))
	hits := 0
	for _, rec := range s.Edges {
		if rec.Edge == "" || rec.Hits < 1 {
			return ErrInvalidSnapshot
		}
		if _, dup := edges[rec.Edge]; dup {
			return ErrInvalidSnapshot
		}
		edges[rec.Edge] = rec.Hits
		hits += rec.Hits
	}
	if hits != s.SeenCount {
		return ErrInvalidSnapshot
	}
	seeds := make(map[string]seedState, len(s.Seeds))
	novel := 0
	for _, rec := range s.Seeds {
		if rec.SeedID == "" || rec.Novel < 0 || rec.Generation > s.Generation {
			return ErrInvalidSnapshot
		}
		if _, dup := seeds[rec.SeedID]; dup {
			return ErrInvalidSnapshot
		}
		seeds[rec.SeedID] = seedState{generation: rec.Generation, novel: rec.Novel}
		if rec.Generation == s.Generation {
			novel += rec.Novel
		}
	}
	if novel != len(edges) {
		return ErrInvalidSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resetting {
		return ErrResetBusy
	}
	c.edges = edges
	c.seeds = seeds
	c.seenCount = s.SeenCount
	c.generation = s.Generation
	return nil
}

// Stats summarizes seeds, edges, first hits, seen occurrences and generation.
func (c *CoverageNoveltyIndex) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := Stats{
		Edges:      len(c.edges),
		Novel:      len(c.edges),
		Seen:       c.seenCount,
		Generation: c.generation,
	}
	for _, seed := range c.seeds {
		if seed.generation == c.generation {
			stats.Seeds++
		}
	}
	return stats
}
