package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
)

var (
	ErrInvalidConfig        = errors.New("invalid config")
	ErrTaskExists           = errors.New("task name already exists")
	ErrTaskUnknown          = errors.New("task is unknown")
	ErrInvalidPriority      = errors.New("invalid priority or ttl")
	ErrQueueFull            = errors.New("pending queue is full")
	ErrLeaseLimit           = errors.New("active lease limit reached")
	ErrNoTask               = errors.New("no claimable task")
	ErrLeaseUnknown         = errors.New("lease is unknown")
	ErrLeaseClosed          = errors.New("lease is already closed")
	ErrLeaseExpired         = errors.New("lease has expired")
	ErrStaleGeneration      = errors.New("lease generation is stale")
	ErrGenerationRegression = errors.New("generation cannot regress or be reused")
	ErrInvalidSnapshot      = errors.New("invalid snapshot")
)

const snapshotVersion = 2

const (
	leaseStatusActive     = "active"
	leaseStatusCompleted  = "completed"
	leaseStatusExpired    = "expired"
	leaseStatusRecycled   = "recycled"
	leaseStatusGeneration = "generation"
)

// Config controls the hard limits and the aging curve of a Scheduler.
type Config struct {
	MaxTasks      int
	MaxLeases     int
	MaxPriority   int
	MaxTTL        uint64
	AgingInterval uint64
	AgingStep     int
}

// Stats is a point-in-time counter view. Derived fields are recomputed on read.
type Stats struct {
	Tasks              int
	Pending            int
	ActiveLeases       int
	Generation         uint64
	Submitted          uint64
	Claimed            uint64
	Renewed            uint64
	Recycled           uint64
	Expired            uint64
	Completed          uint64
	Rejected           uint64
	GenerationAdvances uint64
}

// TaskView is a read-only view of one queued task.
type TaskView struct {
	ID          uint64
	Name        string
	Priority    int
	Incarnation uint64
	Pending     bool
	LeaseID     uint64
	EnqueuedAt  uint64
}

// LeaseView is a read-only view of one lease.
type LeaseView struct {
	ID          uint64
	TaskID      uint64
	TaskName    string
	Worker      string
	Generation  uint64
	Incarnation uint64
	Deadline    uint64
	Active      bool
	Expired     bool
}

type taskRecord struct {
	id          uint64
	name        string
	priority    int
	incarnation uint64
	leaseID     uint64
	enqueuedAt  uint64
	seq         uint64
}

type leaseRecord struct {
	id          uint64
	taskID      uint64
	taskName    string
	worker      string
	generation  uint64
	incarnation uint64
	deadline    uint64
	status      string
}

type counterSet struct {
	submitted          uint64
	claimed            uint64
	renewed            uint64
	recycled           uint64
	expired            uint64
	completed          uint64
	rejected           uint64
	generationAdvances uint64
}

// Scheduler is a concurrent priority queue with aging, leases and snapshots.
type Scheduler struct {
	mu sync.RWMutex

	cfg Config

	generation  uint64
	nextTaskID  uint64
	nextLeaseID uint64
	nextSeq     uint64
	tasks       map[uint64]*taskRecord
	names       map[string]uint64
	leases      map[uint64]*leaseRecord
	counters    counterSet
}

// NewScheduler validates cfg and returns an empty Scheduler.
func NewScheduler(cfg Config) (*Scheduler, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &Scheduler{
		cfg:         cfg,
		nextTaskID:  1,
		nextLeaseID: 1,
		nextSeq:     1,
		tasks:       make(map[uint64]*taskRecord),
		names:       make(map[string]uint64),
		leases:      make(map[uint64]*leaseRecord),
	}, nil
}

func validateConfig(cfg Config) error {
	if cfg.MaxTasks <= 0 || cfg.MaxLeases <= 0 || cfg.MaxPriority <= 0 ||
		cfg.MaxTTL == 0 || cfg.AgingInterval == 0 || cfg.AgingStep <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

func validTTL(cfg Config, ttl, now uint64) bool {
	return ttl != 0 && ttl <= cfg.MaxTTL && now <= math.MaxUint64-ttl
}

func effectivePriority(cfg Config, task *taskRecord, now uint64) int {
	elapsed := uint64(0)
	if now >= task.enqueuedAt {
		elapsed = now - task.enqueuedAt
	}

	intervals := elapsed / cfg.AgingInterval
	step := uint64(cfg.AgingStep)
	var increase uint64
	if intervals != 0 {
		if intervals > math.MaxUint64/step {
			increase = math.MaxUint64
		} else {
			increase = intervals * step
		}
	}

	base := uint64(task.priority)
	maxPriority := uint64(cfg.MaxPriority)
	if base >= maxPriority || increase >= maxPriority-base {
		return cfg.MaxPriority
	}
	return int(base + increase)
}

func taskView(task *taskRecord) TaskView {
	return TaskView{
		ID:          task.id,
		Name:        task.name,
		Priority:    task.priority,
		Incarnation: task.incarnation,
		Pending:     task.leaseID == 0,
		LeaseID:     task.leaseID,
		EnqueuedAt:  task.enqueuedAt,
	}
}

func leaseView(lease *leaseRecord) LeaseView {
	return LeaseView{
		ID:          lease.id,
		TaskID:      lease.taskID,
		TaskName:    lease.taskName,
		Worker:      lease.worker,
		Generation:  lease.generation,
		Incarnation: lease.incarnation,
		Deadline:    lease.deadline,
		Active:      lease.status == leaseStatusActive,
		Expired:     lease.status == leaseStatusExpired,
	}
}

func (s *Scheduler) activeLeaseCountLocked() int {
	count := 0
	for _, lease := range s.leases {
		if lease.status == leaseStatusActive {
			count++
		}
	}
	return count
}

func (s *Scheduler) chooseClaimableLocked(now uint64) *taskRecord {
	var chosen *taskRecord
	chosenPriority := 0

	for _, task := range s.tasks {
		if task.leaseID != 0 {
			continue
		}
		priority := effectivePriority(s.cfg, task, now)
		if chosen == nil || priority > chosenPriority ||
			(priority == chosenPriority && task.seq < chosen.seq) {
			chosen = task
			chosenPriority = priority
		}
	}
	return chosen
}

func (s *Scheduler) enqueueTaskLocked(task *taskRecord, now uint64) {
	task.leaseID = 0
	task.incarnation++
	task.enqueuedAt = now
	task.seq = s.nextSeq
	s.nextSeq++
}

func (s *Scheduler) expireLeaseLocked(lease *leaseRecord, now uint64) {
	if lease.status != leaseStatusActive {
		return
	}
	lease.status = leaseStatusExpired
	if task := s.tasks[lease.taskID]; task != nil {
		s.enqueueTaskLocked(task, now)
	}
	s.counters.expired++
}

func (s *Scheduler) recycleLeaseLocked(lease *leaseRecord, now uint64) {
	lease.status = leaseStatusRecycled
	if task := s.tasks[lease.taskID]; task != nil {
		s.enqueueTaskLocked(task, now)
	}
	s.counters.recycled++
}

func (s *Scheduler) fenceLeaseLocked(lease *leaseRecord, now uint64) {
	lease.status = leaseStatusGeneration
	if task := s.tasks[lease.taskID]; task != nil {
		s.enqueueTaskLocked(task, now)
	}
}

func (s *Scheduler) completeLeaseLocked(lease *leaseRecord) {
	lease.status = leaseStatusCompleted
	delete(s.tasks, lease.taskID)
	delete(s.names, lease.taskName)
	s.counters.completed++
}

func checkLeaseAccessLocked(s *Scheduler, lease *leaseRecord, requestedGeneration uint64) error {
	if requestedGeneration != lease.generation || lease.generation != s.generation {
		return ErrStaleGeneration
	}
	switch lease.status {
	case leaseStatusActive:
		return nil
	case leaseStatusCompleted:
		return ErrLeaseClosed
	case leaseStatusExpired:
		return ErrLeaseExpired
	case leaseStatusRecycled, leaseStatusGeneration:
		return ErrStaleGeneration
	default:
		return ErrLeaseClosed
	}
}

func sortedLeaseIDsLocked(s *Scheduler) []uint64 {
	ids := make([]uint64, 0, len(s.leases))
	for id, lease := range s.leases {
		if lease.status == leaseStatusActive {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Submit enqueues a named task at the given base priority.
func (s *Scheduler) Submit(name string, priority int, now uint64) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if name == "" || priority < 0 || priority > s.cfg.MaxPriority {
		s.counters.rejected++
		return 0, ErrInvalidPriority
	}
	if _, exists := s.names[name]; exists {
		s.counters.rejected++
		return 0, ErrTaskExists
	}
	if len(s.tasks) >= s.cfg.MaxTasks {
		s.counters.rejected++
		return 0, ErrQueueFull
	}

	id := s.nextTaskID
	s.nextTaskID++
	seq := s.nextSeq
	s.nextSeq++

	s.tasks[id] = &taskRecord{
		id:         id,
		name:       name,
		priority:   priority,
		enqueuedAt: now,
		seq:        seq,
	}
	s.names[name] = id
	s.counters.submitted++
	return id, nil
}

// Claim leases the highest effective-priority pending task to worker.
func (s *Scheduler) Claim(worker string, now uint64, ttl uint64) (LeaseView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if worker == "" {
		s.counters.rejected++
		return LeaseView{}, ErrInvalidConfig
	}
	if !validTTL(s.cfg, ttl, now) {
		s.counters.rejected++
		return LeaseView{}, ErrInvalidPriority
	}

	task := s.chooseClaimableLocked(now)
	if task == nil {
		s.counters.rejected++
		return LeaseView{}, ErrNoTask
	}
	if s.activeLeaseCountLocked() >= s.cfg.MaxLeases {
		s.counters.rejected++
		return LeaseView{}, ErrLeaseLimit
	}

	leaseID := s.nextLeaseID
	s.nextLeaseID++
	task.leaseID = leaseID

	lease := &leaseRecord{
		id:          leaseID,
		taskID:      task.id,
		taskName:    task.name,
		worker:      worker,
		generation:  s.generation,
		incarnation: task.incarnation,
		deadline:    now + ttl,
		status:      leaseStatusActive,
	}
	s.leases[leaseID] = lease
	s.counters.claimed++
	return leaseView(lease), nil
}

// Renew extends an active lease that still matches the current generation.
func (s *Scheduler) Renew(leaseID uint64, generation uint64, ttl uint64, now uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validTTL(s.cfg, ttl, now) {
		s.counters.rejected++
		return ErrInvalidPriority
	}
	lease, exists := s.leases[leaseID]
	if !exists {
		s.counters.rejected++
		return ErrLeaseUnknown
	}
	if err := checkLeaseAccessLocked(s, lease, generation); err != nil {
		s.counters.rejected++
		return err
	}
	if lease.deadline <= now {
		s.expireLeaseLocked(lease, now)
		s.counters.rejected++
		return ErrLeaseExpired
	}

	lease.deadline = now + ttl
	s.counters.renewed++
	return nil
}

// Recycle closes a lease and puts its task back at the tail of the queue.
func (s *Scheduler) Recycle(leaseID uint64, generation uint64, now uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	lease, exists := s.leases[leaseID]
	if !exists {
		s.counters.rejected++
		return ErrLeaseUnknown
	}
	if err := checkLeaseAccessLocked(s, lease, generation); err != nil {
		s.counters.rejected++
		return err
	}
	if lease.deadline <= now {
		s.expireLeaseLocked(lease, now)
		s.counters.rejected++
		return ErrLeaseExpired
	}

	s.recycleLeaseLocked(lease, now)
	return nil
}

// Complete closes a lease and retires its task permanently.
func (s *Scheduler) Complete(leaseID uint64, generation uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	lease, exists := s.leases[leaseID]
	if !exists {
		s.counters.rejected++
		return ErrLeaseUnknown
	}
	if err := checkLeaseAccessLocked(s, lease, generation); err != nil {
		s.counters.rejected++
		return err
	}

	s.completeLeaseLocked(lease)
	return nil
}

// ExpireLeases recycles every active lease whose deadline is at or before now.
func (s *Scheduler) ExpireLeases(now uint64) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	expired := 0
	for _, leaseID := range sortedLeaseIDsLocked(s) {
		lease := s.leases[leaseID]
		if lease.status == leaseStatusActive && lease.deadline <= now {
			s.expireLeaseLocked(lease, now)
			expired++
		}
	}
	return expired
}

// AdvanceGeneration moves the scheduler to a strictly greater generation.
func (s *Scheduler) AdvanceGeneration(generation uint64, now uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if generation <= s.generation {
		s.counters.rejected++
		return ErrGenerationRegression
	}

	s.generation = generation
	for _, leaseID := range sortedLeaseIDsLocked(s) {
		s.fenceLeaseLocked(s.leases[leaseID], now)
	}
	s.counters.generationAdvances++
	return nil
}

// Stats returns the current counters with derived fields recomputed.
func (s *Scheduler) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := Stats{
		Tasks:              len(s.tasks),
		Generation:         s.generation,
		Submitted:          s.counters.submitted,
		Claimed:            s.counters.claimed,
		Renewed:            s.counters.renewed,
		Recycled:           s.counters.recycled,
		Expired:            s.counters.expired,
		Completed:          s.counters.completed,
		Rejected:           s.counters.rejected,
		GenerationAdvances: s.counters.generationAdvances,
	}
	for _, task := range s.tasks {
		if task.leaseID == 0 {
			stats.Pending++
		}
	}
	for _, lease := range s.leases {
		if lease.status == leaseStatusActive {
			stats.ActiveLeases++
		}
	}
	return stats
}

// Task returns one task's state.
func (s *Scheduler) Task(id uint64) (TaskView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	task, exists := s.tasks[id]
	if !exists {
		return TaskView{}, ErrTaskUnknown
	}
	return taskView(task), nil
}

// Lease returns one lease's state.
func (s *Scheduler) Lease(id uint64) (LeaseView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	lease, exists := s.leases[id]
	if !exists {
		return LeaseView{}, ErrLeaseUnknown
	}
	return leaseView(lease), nil
}

// EffectivePriority reports a task's aged priority at the logical time now.
func (s *Scheduler) EffectivePriority(id uint64, now uint64) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	task, exists := s.tasks[id]
	if !exists {
		return 0, ErrTaskUnknown
	}
	return effectivePriority(s.cfg, task, now), nil
}

type snapshotConfig struct {
	MaxTasks      int    `json:"max_tasks"`
	MaxLeases     int    `json:"max_leases"`
	MaxPriority   int    `json:"max_priority"`
	MaxTTL        uint64 `json:"max_ttl"`
	AgingInterval uint64 `json:"aging_interval"`
	AgingStep     int    `json:"aging_step"`
}

func snapshotConfigFrom(cfg Config) snapshotConfig {
	return snapshotConfig{
		MaxTasks:      cfg.MaxTasks,
		MaxLeases:     cfg.MaxLeases,
		MaxPriority:   cfg.MaxPriority,
		MaxTTL:        cfg.MaxTTL,
		AgingInterval: cfg.AgingInterval,
		AgingStep:     cfg.AgingStep,
	}
}

func (cfg snapshotConfig) toConfig() Config {
	return Config{
		MaxTasks:      cfg.MaxTasks,
		MaxLeases:     cfg.MaxLeases,
		MaxPriority:   cfg.MaxPriority,
		MaxTTL:        cfg.MaxTTL,
		AgingInterval: cfg.AgingInterval,
		AgingStep:     cfg.AgingStep,
	}
}

type snapshotTask struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	Priority    int    `json:"priority"`
	Incarnation uint64 `json:"incarnation"`
	Pending     bool   `json:"pending"`
	LeaseID     uint64 `json:"lease_id"`
	EnqueuedAt  uint64 `json:"enqueued_at"`
	Seq         uint64 `json:"seq"`
}

type snapshotLease struct {
	ID          uint64 `json:"id"`
	TaskID      uint64 `json:"task_id"`
	TaskName    string `json:"task_name"`
	Worker      string `json:"worker"`
	Generation  uint64 `json:"generation"`
	Incarnation uint64 `json:"incarnation"`
	Deadline    uint64 `json:"deadline"`
	Active      bool   `json:"active"`
	Expired     bool   `json:"expired"`
	Status      string `json:"status"`
}

type snapshotCounters struct {
	Submitted          uint64 `json:"submitted"`
	Claimed            uint64 `json:"claimed"`
	Renewed            uint64 `json:"renewed"`
	Recycled           uint64 `json:"recycled"`
	Expired            uint64 `json:"expired"`
	Completed          uint64 `json:"completed"`
	Rejected           uint64 `json:"rejected"`
	GenerationAdvances uint64 `json:"generation_advances"`
}

func snapshotCountersFrom(counters counterSet) snapshotCounters {
	return snapshotCounters{
		Submitted:          counters.submitted,
		Claimed:            counters.claimed,
		Renewed:            counters.renewed,
		Recycled:           counters.recycled,
		Expired:            counters.expired,
		Completed:          counters.completed,
		Rejected:           counters.rejected,
		GenerationAdvances: counters.generationAdvances,
	}
}

type snapshotDocument struct {
	Version     int              `json:"version"`
	Config      snapshotConfig   `json:"config"`
	Generation  uint64           `json:"generation"`
	NextTaskID  uint64           `json:"next_task_id"`
	NextLeaseID uint64           `json:"next_lease_id"`
	NextSeq     uint64           `json:"next_seq"`
	Tasks       []snapshotTask   `json:"tasks"`
	Leases      []snapshotLease  `json:"leases"`
	Counters    snapshotCounters `json:"counters"`
}

type restoredSnapshot struct {
	cfg         Config
	generation  uint64
	nextTaskID  uint64
	nextLeaseID uint64
	nextSeq     uint64
	tasks       map[uint64]*taskRecord
	names       map[string]uint64
	leases      map[uint64]*leaseRecord
	counters    counterSet
}

func (s *Scheduler) buildSnapshotDocumentLocked() snapshotDocument {
	doc := snapshotDocument{
		Version:     snapshotVersion,
		Config:      snapshotConfigFrom(s.cfg),
		Generation:  s.generation,
		NextTaskID:  s.nextTaskID,
		NextLeaseID: s.nextLeaseID,
		NextSeq:     s.nextSeq,
		Tasks:       make([]snapshotTask, 0, len(s.tasks)),
		Leases:      make([]snapshotLease, 0, len(s.leases)),
		Counters:    snapshotCountersFrom(s.counters),
	}

	taskIDs := make([]uint64, 0, len(s.tasks))
	for id := range s.tasks {
		taskIDs = append(taskIDs, id)
	}
	sort.Slice(taskIDs, func(i, j int) bool { return taskIDs[i] < taskIDs[j] })
	for _, id := range taskIDs {
		task := s.tasks[id]
		doc.Tasks = append(doc.Tasks, snapshotTask{
			ID:          task.id,
			Name:        task.name,
			Priority:    task.priority,
			Incarnation: task.incarnation,
			Pending:     task.leaseID == 0,
			LeaseID:     task.leaseID,
			EnqueuedAt:  task.enqueuedAt,
			Seq:         task.seq,
		})
	}

	leaseIDs := make([]uint64, 0, len(s.leases))
	for id := range s.leases {
		leaseIDs = append(leaseIDs, id)
	}
	sort.Slice(leaseIDs, func(i, j int) bool { return leaseIDs[i] < leaseIDs[j] })
	for _, id := range leaseIDs {
		lease := s.leases[id]
		doc.Leases = append(doc.Leases, snapshotLease{
			ID:          lease.id,
			TaskID:      lease.taskID,
			TaskName:    lease.taskName,
			Worker:      lease.worker,
			Generation:  lease.generation,
			Incarnation: lease.incarnation,
			Deadline:    lease.deadline,
			Active:      lease.status == leaseStatusActive,
			Expired:     lease.status == leaseStatusExpired,
			Status:      lease.status,
		})
	}
	return doc
}

// Snapshot serializes the whole scheduler state deterministically.
func (s *Scheduler) Snapshot() ([]byte, error) {
	s.mu.RLock()
	doc := s.buildSnapshotDocumentLocked()
	s.mu.RUnlock()

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal scheduler snapshot: %w", err)
	}
	return data, nil
}

func invalidSnapshotf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSnapshot, fmt.Sprintf(format, args...))
}

func parseSnapshot(data []byte) (*restoredSnapshot, error) {
	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, invalidSnapshotf("decode: %v", err)
	}
	if doc.Version != snapshotVersion {
		return nil, invalidSnapshotf("unsupported version %d", doc.Version)
	}

	cfg := doc.Config.toConfig()
	if err := validateConfig(cfg); err != nil {
		return nil, invalidSnapshotf("config: %v", err)
	}
	if doc.NextTaskID == 0 || doc.NextLeaseID == 0 || doc.NextSeq == 0 {
		return nil, invalidSnapshotf("watermark is zero")
	}
	if uint64(len(doc.Tasks)) > uint64(cfg.MaxTasks) {
		return nil, invalidSnapshotf("task count exceeds config capacity")
	}

	activeLeases := 0
	for _, lease := range doc.Leases {
		if lease.Active {
			activeLeases++
		}
	}
	if activeLeases > cfg.MaxLeases {
		return nil, invalidSnapshotf("active lease count exceeds config capacity")
	}
	if doc.Counters.Submitted != doc.NextTaskID-1 {
		return nil, invalidSnapshotf("submitted counter does not match task watermark")
	}
	if uint64(len(doc.Leases)) != doc.NextLeaseID-1 || doc.Counters.Claimed != doc.NextLeaseID-1 {
		return nil, invalidSnapshotf("lease records or claimed counter do not match lease watermark")
	}
	if uint64(len(doc.Tasks))+doc.Counters.Completed != doc.NextTaskID-1 {
		return nil, invalidSnapshotf("live and completed tasks do not match task watermark")
	}

	state := &restoredSnapshot{
		cfg:         cfg,
		generation:  doc.Generation,
		nextTaskID:  doc.NextTaskID,
		nextLeaseID: doc.NextLeaseID,
		nextSeq:     doc.NextSeq,
		tasks:       make(map[uint64]*taskRecord, len(doc.Tasks)),
		names:       make(map[string]uint64, len(doc.Tasks)),
		leases:      make(map[uint64]*leaseRecord, len(doc.Leases)),
		counters: counterSet{
			submitted:          doc.Counters.Submitted,
			claimed:            doc.Counters.Claimed,
			renewed:            doc.Counters.Renewed,
			recycled:           doc.Counters.Recycled,
			expired:            doc.Counters.Expired,
			completed:          doc.Counters.Completed,
			rejected:           doc.Counters.Rejected,
			generationAdvances: doc.Counters.GenerationAdvances,
		},
	}

	for _, item := range doc.Tasks {
		if item.ID == 0 || item.Name == "" || item.Priority < 0 || item.Priority > cfg.MaxPriority {
			return nil, invalidSnapshotf("invalid task %+v", item)
		}
		if item.ID >= doc.NextTaskID || item.Seq == 0 || item.Seq >= doc.NextSeq {
			return nil, invalidSnapshotf("task watermark or sequence is inconsistent: %d", item.ID)
		}
		if item.Pending != (item.LeaseID == 0) {
			return nil, invalidSnapshotf("task pending flag is inconsistent: %d", item.ID)
		}
		if _, exists := state.names[item.Name]; exists {
			return nil, invalidSnapshotf("duplicate task name %q", item.Name)
		}
		state.tasks[item.ID] = &taskRecord{
			id:          item.ID,
			name:        item.Name,
			priority:    item.Priority,
			incarnation: item.Incarnation,
			leaseID:     item.LeaseID,
			enqueuedAt:  item.EnqueuedAt,
			seq:         item.Seq,
		}
		state.names[item.Name] = item.ID
	}

	for _, item := range doc.Leases {
		status := item.Status
		switch status {
		case leaseStatusActive:
			if !item.Active || item.Expired {
				return nil, invalidSnapshotf("active lease flags inconsistent: %d", item.ID)
			}
			if item.Deadline == 0 {
				return nil, invalidSnapshotf("active lease has zero deadline: %d", item.ID)
			}
		case leaseStatusExpired:
			if item.Active || !item.Expired {
				return nil, invalidSnapshotf("expired lease flags inconsistent: %d", item.ID)
			}
		case leaseStatusCompleted, leaseStatusRecycled, leaseStatusGeneration:
			if item.Active || item.Expired {
				return nil, invalidSnapshotf("closed lease flags inconsistent: %d", item.ID)
			}
		default:
			return nil, invalidSnapshotf("unknown lease status %q", item.Status)
		}
		if item.ID == 0 || item.Worker == "" || item.ID >= doc.NextLeaseID {
			return nil, invalidSnapshotf("invalid lease identity: %+v", item)
		}
		if item.Generation > doc.Generation {
			return nil, invalidSnapshotf("lease generation exceeds scheduler generation: %d", item.ID)
		}
		if _, exists := state.leases[item.ID]; exists {
			return nil, invalidSnapshotf("duplicate lease id %d", item.ID)
		}
		state.leases[item.ID] = &leaseRecord{
			id:          item.ID,
			taskID:      item.TaskID,
			taskName:    item.TaskName,
			worker:      item.Worker,
			generation:  item.Generation,
			incarnation: item.Incarnation,
			deadline:    item.Deadline,
			status:      status,
		}
	}

	if err := validateSnapshotReferences(state); err != nil {
		return nil, err
	}
	return state, nil
}

func validateSnapshotReferences(state *restoredSnapshot) error {
	for _, task := range state.tasks {
		if task.leaseID == 0 {
			continue
		}
		lease := state.leases[task.leaseID]
		if lease == nil || lease.status != leaseStatusActive ||
			lease.taskID != task.id || lease.taskName != task.name ||
			lease.incarnation != task.incarnation {
			return invalidSnapshotf("task %d points to inconsistent lease %d", task.id, task.leaseID)
		}
	}

	for _, lease := range state.leases {
		task, taskExists := state.tasks[lease.taskID]
		switch lease.status {
		case leaseStatusActive:
			if !taskExists || task.leaseID != lease.id {
				return invalidSnapshotf("active lease %d is not bound to its task", lease.id)
			}
		case leaseStatusCompleted:
			if taskExists {
				return invalidSnapshotf("completed lease %d still has a live task", lease.id)
			}
		case leaseStatusExpired, leaseStatusRecycled, leaseStatusGeneration:
			if taskExists {
				if task.leaseID == lease.id || lease.incarnation >= task.incarnation {
					return invalidSnapshotf("terminal lease %d was not superseded", lease.id)
				}
				continue
			}
			if !snapshotTaskWasCompletedLater(state.leases, lease) {
				return invalidSnapshotf("terminal lease %d has a missing task without completion", lease.id)
			}
		}
	}
	return nil
}

func snapshotTaskWasCompletedLater(leases map[uint64]*leaseRecord, old *leaseRecord) bool {
	for _, candidate := range leases {
		if candidate.status == leaseStatusCompleted &&
			candidate.taskID == old.taskID &&
			candidate.incarnation >= old.incarnation {
			return true
		}
	}
	return false
}

// Restore validates a snapshot completely and swaps it in only on success.
func (s *Scheduler) Restore(data []byte) error {
	candidate, err := parseSnapshot(data)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if candidate.generation < s.generation ||
		candidate.nextTaskID < s.nextTaskID ||
		candidate.nextLeaseID < s.nextLeaseID ||
		candidate.nextSeq < s.nextSeq {
		return invalidSnapshotf("snapshot watermark would regress current scheduler")
	}

	s.cfg = candidate.cfg
	s.generation = candidate.generation
	s.nextTaskID = candidate.nextTaskID
	s.nextLeaseID = candidate.nextLeaseID
	s.nextSeq = candidate.nextSeq
	s.tasks = candidate.tasks
	s.names = candidate.names
	s.leases = candidate.leases
	s.counters = candidate.counters
	return nil
}
