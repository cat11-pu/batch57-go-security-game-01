package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidConfig       = errors.New("invalid config")
	ErrChainExists         = errors.New("chain already exists")
	ErrChainUnknown        = errors.New("chain is unknown")
	ErrInvalidQuest        = errors.New("invalid quest definition")
	ErrQuestUnknown        = errors.New("quest is unknown")
	ErrQuestCompleted      = errors.New("quest already completed by this run")
	ErrPrereqLocked        = errors.New("quest prerequisites are not met")
	ErrBudgetExhausted     = errors.New("generation reward budget exhausted")
	ErrCapacityExceeded    = errors.New("capacity exceeded")
	ErrRunUnknown          = errors.New("run is unknown")
	ErrRunClosed           = errors.New("run is closed")
	ErrGenerationStale     = errors.New("run generation is stale")
	ErrGenerationExhausted = errors.New("generation cannot advance further")
	ErrInvalidSnapshot     = errors.New("invalid snapshot")
)

var errBadQuest = errors.New("bad quest definition")

const maxInt64 = int64(^uint64(0) >> 1)

const snapshotVersion = 1

// Config controls the hard limits of a Board.
type Config struct {
	MaxChains int
	MaxRuns   int
	MaxQuests int
	MaxReward int64
}

func (c Config) valid() bool {
	return c.MaxChains > 0 && c.MaxRuns > 0 && c.MaxQuests > 0 && c.MaxReward > 0
}

// QuestSpec is the immutable definition of one quest in a chain.
type QuestSpec struct {
	Name     string
	Reward   int64
	Requires []string
}

// ChainInfo is a read-only view of one quest chain.
type ChainInfo struct {
	Name       string
	Generation uint64
	Budget     int64
	Used       int64
	Quests     int
	ActiveRuns int
	StaleRuns  int
}

// QuestInfo is a read-only view of one quest definition.
type QuestInfo struct {
	Name     string
	Reward   int64
	Requires []string
}

// RunInfo is a read-only view of one run. Completed is sorted by name.
type RunInfo struct {
	ID         uint64
	Chain      string
	Generation uint64
	Active     bool
	Stale      bool
	Settled    int64
	Completed  []string
}

// Stats is a point-in-time counter view. Chains and ActiveRuns are derived.
type Stats struct {
	Chains        int
	ActiveRuns    int
	RunsOpened    uint64
	RunsClosed    uint64
	RunsAbandoned uint64
	RunsRetired   uint64
	QuestsDone    uint64
	RewardsPaid   int64
	Generations   uint64
	Rejected      uint64
}

type quest struct {
	name     string
	reward   int64
	requires []string
}

type chain struct {
	name       string
	generation uint64
	budget     int64
	used       int64
	quests     map[string]*quest
}

type run struct {
	id         uint64
	chain      string
	generation uint64
	active     bool
	settled    int64
	completed  map[string]bool
}

// QuestBoard is a concurrent quest-chain state machine with per-generation reward
// quotas and atomic snapshots.
type QuestBoard struct {
	mu         sync.RWMutex
	cfg        Config
	chains     map[string]*chain
	runs       map[uint64]*run
	nextRunID  uint64
	activeRuns int
	stats      Stats
}

// NewBoard validates cfg and returns an empty QuestBoard.
func NewBoard(cfg Config) (*QuestBoard, error) {
	if !cfg.valid() {
		return nil, ErrInvalidConfig
	}
	return &QuestBoard{
		cfg:       cfg,
		chains:    make(map[string]*chain),
		runs:      make(map[uint64]*run),
		nextRunID: 1,
	}, nil
}

// OpenChain registers a chain at generation zero with a fresh reward budget.
// Every quest name must be unique, every reward must be positive and at most
// Config.MaxReward, and Requires must reference quests of the same chain
// without duplicates, self references or cycles.
func (b *QuestBoard) OpenChain(name string, budget int64, quests []QuestSpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if name == "" || budget <= 0 {
		b.stats.Rejected++
		return ErrInvalidConfig
	}
	if _, ok := b.chains[name]; ok {
		b.stats.Rejected++
		return ErrChainExists
	}
	if len(b.chains) >= b.cfg.MaxChains {
		b.stats.Rejected++
		return ErrCapacityExceeded
	}
	if len(quests) == 0 {
		b.stats.Rejected++
		return ErrInvalidQuest
	}
	if len(quests) > b.cfg.MaxQuests {
		b.stats.Rejected++
		return ErrCapacityExceeded
	}
	built, err := buildQuests(quests, b.cfg.MaxReward)
	if err != nil {
		b.stats.Rejected++
		return ErrInvalidQuest
	}
	b.chains[name] = &chain{name: name, budget: budget, quests: built}
	return nil
}

// AdvanceGeneration retires every active run of the chain, resets the reward
// budget of the new generation and returns the new generation number.
func (b *QuestBoard) AdvanceGeneration(name string) (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.chains[name]
	if !ok {
		b.stats.Rejected++
		return 0, ErrChainUnknown
	}
	if c.generation == ^uint64(0) {
		b.stats.Rejected++
		return c.generation, ErrGenerationExhausted
	}
	for _, r := range b.runs {
		if r.chain == name && r.active {
			r.active = false
			b.activeRuns--
			b.stats.RunsClosed++
			b.stats.RunsRetired++
		}
	}
	c.generation++
	c.used = 0
	b.stats.Generations++
	return c.generation, nil
}

// StartRun opens a run bound to the current generation of the chain.
func (b *QuestBoard) StartRun(chainName string) (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.chains[chainName]
	if !ok {
		b.stats.Rejected++
		return 0, ErrChainUnknown
	}
	if b.activeRuns >= b.cfg.MaxRuns {
		b.stats.Rejected++
		return 0, ErrCapacityExceeded
	}
	id := b.nextRunID
	b.nextRunID++
	b.runs[id] = &run{
		id:         id,
		chain:      chainName,
		generation: c.generation,
		active:     true,
		completed:  make(map[string]bool),
	}
	b.activeRuns++
	b.stats.RunsOpened++
	return id, nil
}

// CompleteQuest unlocks questName for the run, settles its reward from the
// chain's current-generation budget and returns the reward. A run whose
// generation was retired is rejected with ErrGenerationStale even though
// retirement also closed it.
func (b *QuestBoard) CompleteQuest(runID uint64, questName string) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.runs[runID]
	if !ok {
		b.stats.Rejected++
		return 0, ErrRunUnknown
	}
	c := b.chains[r.chain]
	if r.generation != c.generation {
		b.stats.Rejected++
		return 0, ErrGenerationStale
	}
	if !r.active {
		b.stats.Rejected++
		return 0, ErrRunClosed
	}
	q, ok := c.quests[questName]
	if !ok {
		b.stats.Rejected++
		return 0, ErrQuestUnknown
	}
	if r.completed[questName] {
		b.stats.Rejected++
		return 0, ErrQuestCompleted
	}
	for _, req := range q.requires {
		if !r.completed[req] {
			b.stats.Rejected++
			return 0, ErrPrereqLocked
		}
	}
	if q.reward > c.budget-c.used {
		b.stats.Rejected++
		return 0, ErrBudgetExhausted
	}
	r.completed[questName] = true
	r.settled += q.reward
	c.used += q.reward
	b.stats.QuestsDone++
	b.stats.RewardsPaid += q.reward
	return q.reward, nil
}

// AbandonRun closes a live run without refunding settled rewards. A run from a
// retired generation is rejected with ErrGenerationStale.
func (b *QuestBoard) AbandonRun(runID uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.runs[runID]
	if !ok {
		b.stats.Rejected++
		return ErrRunUnknown
	}
	c := b.chains[r.chain]
	if r.generation != c.generation {
		b.stats.Rejected++
		return ErrGenerationStale
	}
	if !r.active {
		b.stats.Rejected++
		return ErrRunClosed
	}
	r.active = false
	b.activeRuns--
	b.stats.RunsClosed++
	b.stats.RunsAbandoned++
	return nil
}

// ChainInfo returns the chain's generation, budget accounting and run counts.
func (b *QuestBoard) ChainInfo(name string) (ChainInfo, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	c, ok := b.chains[name]
	if !ok {
		return ChainInfo{}, ErrChainUnknown
	}
	info := ChainInfo{
		Name:       c.name,
		Generation: c.generation,
		Budget:     c.budget,
		Used:       c.used,
		Quests:     len(c.quests),
	}
	for _, r := range b.runs {
		if r.chain != name {
			continue
		}
		if r.active {
			info.ActiveRuns++
		}
		if r.generation < c.generation {
			info.StaleRuns++
		}
	}
	return info, nil
}

// QuestInfo returns one quest definition.
func (b *QuestBoard) QuestInfo(chainName, questName string) (QuestInfo, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	c, ok := b.chains[chainName]
	if !ok {
		return QuestInfo{}, ErrChainUnknown
	}
	q, ok := c.quests[questName]
	if !ok {
		return QuestInfo{}, ErrQuestUnknown
	}
	return QuestInfo{
		Name:     q.name,
		Reward:   q.reward,
		Requires: append([]string(nil), q.requires...),
	}, nil
}

// RunInfo returns one run. Completed is a sorted copy.
func (b *QuestBoard) RunInfo(id uint64) (RunInfo, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	r, ok := b.runs[id]
	if !ok {
		return RunInfo{}, ErrRunUnknown
	}
	c := b.chains[r.chain]
	completed := make([]string, 0, len(r.completed))
	for name := range r.completed {
		completed = append(completed, name)
	}
	sort.Strings(completed)
	return RunInfo{
		ID:         r.id,
		Chain:      r.chain,
		Generation: r.generation,
		Active:     r.active,
		Stale:      r.generation < c.generation,
		Settled:    r.settled,
		Completed:  completed,
	}, nil
}

// Snapshot serializes the whole board deterministically.
func (b *QuestBoard) Snapshot() ([]byte, error) {
	snap := b.buildSnapshot()
	return json.Marshal(snap)
}

// buildSnapshot takes a consistent read view and returns a detached value:
// every slice inside snap is freshly allocated, so JSON encoding can run
// without holding the board lock and cannot block settlement writers.
func (b *QuestBoard) buildSnapshot() snapshotState {
	b.mu.RLock()
	defer b.mu.RUnlock()
	snap := snapshotState{
		Version:   snapshotVersion,
		Config:    b.cfg,
		NextRunID: b.nextRunID,
		Stats:     b.statsWithDerivedLocked(),
	}
	names := make([]string, 0, len(b.chains))
	for name := range b.chains {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		c := b.chains[name]
		sc := snapshotChain{Name: c.name, Generation: c.generation, Budget: c.budget, Used: c.used}
		questNames := make([]string, 0, len(c.quests))
		for questName := range c.quests {
			questNames = append(questNames, questName)
		}
		sort.Strings(questNames)
		for _, questName := range questNames {
			q := c.quests[questName]
			sc.Quests = append(sc.Quests, snapshotQuest{
				Name:     q.name,
				Reward:   q.reward,
				Requires: append([]string(nil), q.requires...),
			})
		}
		snap.Chains = append(snap.Chains, sc)
	}
	ids := make([]uint64, 0, len(b.runs))
	for id := range b.runs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		r := b.runs[id]
		completed := make([]string, 0, len(r.completed))
		for name := range r.completed {
			completed = append(completed, name)
		}
		sort.Strings(completed)
		snap.Runs = append(snap.Runs, snapshotRun{
			ID:         r.id,
			Chain:      r.chain,
			Generation: r.generation,
			Active:     r.active,
			Settled:    r.settled,
			Completed:  completed,
		})
	}
	return snap
}

// Restore validates a snapshot into temporary state and swaps the whole board
// only when every invariant holds. On failure the board is left untouched.
func (b *QuestBoard) Restore(data []byte) error {
	var snap snapshotState
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion || !snap.Config.valid() || snap.NextRunID == 0 {
		return ErrInvalidSnapshot
	}
	if len(snap.Chains) > snap.Config.MaxChains {
		return ErrInvalidSnapshot
	}
	chains := make(map[string]*chain, len(snap.Chains))
	for _, sc := range snap.Chains {
		if sc.Name == "" || sc.Budget <= 0 || sc.Used < 0 || sc.Used > sc.Budget {
			return ErrInvalidSnapshot
		}
		if _, ok := chains[sc.Name]; ok {
			return ErrInvalidSnapshot
		}
		if len(sc.Quests) == 0 || len(sc.Quests) > snap.Config.MaxQuests {
			return ErrInvalidSnapshot
		}
		specs := make([]QuestSpec, 0, len(sc.Quests))
		for _, sq := range sc.Quests {
			specs = append(specs, QuestSpec{Name: sq.Name, Reward: sq.Reward, Requires: sq.Requires})
		}
		built, err := buildQuests(specs, snap.Config.MaxReward)
		if err != nil {
			return ErrInvalidSnapshot
		}
		chains[sc.Name] = &chain{
			name:       sc.Name,
			generation: sc.Generation,
			budget:     sc.Budget,
			used:       sc.Used,
			quests:     built,
		}
	}
	perGeneration := make(map[string]int64, len(chains))
	runs := make(map[uint64]*run, len(snap.Runs))
	active := 0
	for _, sr := range snap.Runs {
		if sr.ID == 0 || sr.ID >= snap.NextRunID || sr.Settled < 0 {
			return ErrInvalidSnapshot
		}
		if _, ok := runs[sr.ID]; ok {
			return ErrInvalidSnapshot
		}
		c, ok := chains[sr.Chain]
		if !ok {
			return ErrInvalidSnapshot
		}
		if sr.Generation > c.generation {
			return ErrInvalidSnapshot
		}
		if sr.Active && sr.Generation != c.generation {
			return ErrInvalidSnapshot
		}
		r := &run{
			id:         sr.ID,
			chain:      sr.Chain,
			generation: sr.Generation,
			active:     sr.Active,
			settled:    sr.Settled,
			completed:  make(map[string]bool, len(sr.Completed)),
		}
		var sum int64
		for _, questName := range sr.Completed {
			q, ok := c.quests[questName]
			if !ok {
				return ErrInvalidSnapshot
			}
			if r.completed[questName] {
				return ErrInvalidSnapshot
			}
			if q.reward > maxInt64-sum {
				return ErrInvalidSnapshot
			}
			sum += q.reward
			r.completed[questName] = true
		}
		if sum != sr.Settled {
			return ErrInvalidSnapshot
		}
		for questName := range r.completed {
			for _, req := range c.quests[questName].requires {
				if !r.completed[req] {
					return ErrInvalidSnapshot
				}
			}
		}
		if sr.Active {
			active++
			if active > snap.Config.MaxRuns {
				return ErrInvalidSnapshot
			}
		}
		if sr.Generation == c.generation {
			if sr.Settled > maxInt64-perGeneration[sr.Chain] {
				return ErrInvalidSnapshot
			}
			perGeneration[sr.Chain] += sr.Settled
		}
		runs[sr.ID] = r
	}
	for name, c := range chains {
		if c.used != perGeneration[name] {
			return ErrInvalidSnapshot
		}
	}
	if snap.Stats.RewardsPaid < 0 {
		return ErrInvalidSnapshot
	}
	stats := snap.Stats
	stats.Chains = len(chains)
	stats.ActiveRuns = active
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = snap.Config
	b.chains = chains
	b.runs = runs
	b.nextRunID = snap.NextRunID
	b.activeRuns = active
	b.stats = stats
	return nil
}

// Stats returns the current counters.
func (b *QuestBoard) Stats() Stats {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.statsWithDerivedLocked()
}

func (b *QuestBoard) statsWithDerivedLocked() Stats {
	s := b.stats
	s.Chains = len(b.chains)
	s.ActiveRuns = b.activeRuns
	return s
}

func buildQuests(specs []QuestSpec, maxReward int64) (map[string]*quest, error) {
	if len(specs) == 0 {
		return nil, errBadQuest
	}
	out := make(map[string]*quest, len(specs))
	for _, spec := range specs {
		if spec.Name == "" {
			return nil, errBadQuest
		}
		if _, ok := out[spec.Name]; ok {
			return nil, errBadQuest
		}
		if spec.Reward <= 0 || spec.Reward > maxReward {
			return nil, errBadQuest
		}
		seen := make(map[string]struct{}, len(spec.Requires))
		for _, req := range spec.Requires {
			if req == spec.Name {
				return nil, errBadQuest
			}
			if _, dup := seen[req]; dup {
				return nil, errBadQuest
			}
			seen[req] = struct{}{}
		}
		out[spec.Name] = &quest{
			name:     spec.Name,
			reward:   spec.Reward,
			requires: append([]string(nil), spec.Requires...),
		}
	}
	for _, q := range out {
		for _, req := range q.requires {
			if _, ok := out[req]; !ok {
				return nil, errBadQuest
			}
		}
	}
	indegree := make(map[string]int, len(out))
	dependents := make(map[string][]string, len(out))
	for name, q := range out {
		indegree[name] = len(q.requires)
		for _, req := range q.requires {
			dependents[req] = append(dependents[req], name)
		}
	}
	queue := make([]string, 0, len(out))
	for name, degree := range indegree {
		if degree == 0 {
			queue = append(queue, name)
		}
	}
	ordered := 0
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		ordered++
		for _, dependent := range dependents[name] {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				queue = append(queue, dependent)
			}
		}
	}
	if ordered != len(out) {
		return nil, errBadQuest
	}
	return out, nil
}

type snapshotState struct {
	Version   int             `json:"version"`
	Config    Config          `json:"config"`
	Chains    []snapshotChain `json:"chains"`
	Runs      []snapshotRun   `json:"runs"`
	NextRunID uint64          `json:"next_run_id"`
	Stats     Stats           `json:"stats"`
}

type snapshotChain struct {
	Name       string          `json:"name"`
	Generation uint64          `json:"generation"`
	Budget     int64           `json:"budget"`
	Used       int64           `json:"used"`
	Quests     []snapshotQuest `json:"quests"`
}

type snapshotQuest struct {
	Name     string   `json:"name"`
	Reward   int64    `json:"reward"`
	Requires []string `json:"requires"`
}

type snapshotRun struct {
	ID         uint64   `json:"id"`
	Chain      string   `json:"chain"`
	Generation uint64   `json:"generation"`
	Active     bool     `json:"active"`
	Settled    int64    `json:"settled"`
	Completed  []string `json:"completed"`
}
