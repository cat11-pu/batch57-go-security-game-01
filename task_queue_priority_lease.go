package task

import "errors"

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

var errNotImplemented = errors.New("not implemented")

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

// Scheduler is a concurrent priority queue with aging, leases and snapshots.
type Scheduler struct{}

// NewScheduler validates cfg and returns an empty Scheduler.
func NewScheduler(cfg Config) (*Scheduler, error) {
	return &Scheduler{}, nil
}

// Submit enqueues a named task at the given base priority.
func (s *Scheduler) Submit(name string, priority int, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// Claim leases the highest effective-priority pending task to worker.
func (s *Scheduler) Claim(worker string, now uint64, ttl uint64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Renew extends an active lease that still matches the current generation.
func (s *Scheduler) Renew(leaseID uint64, generation uint64, ttl uint64, now uint64) error {
	return errNotImplemented
}

// Recycle closes a lease and puts its task back at the tail of the queue.
func (s *Scheduler) Recycle(leaseID uint64, generation uint64, now uint64) error {
	return errNotImplemented
}

// Complete closes a lease and retires its task permanently.
func (s *Scheduler) Complete(leaseID uint64, generation uint64) error {
	return errNotImplemented
}

// ExpireLeases recycles every active lease whose deadline is at or before now.
func (s *Scheduler) ExpireLeases(now uint64) int {
	return 0
}

// AdvanceGeneration moves the scheduler to a strictly greater generation.
func (s *Scheduler) AdvanceGeneration(generation uint64, now uint64) error {
	return errNotImplemented
}

// Snapshot serializes the whole scheduler state deterministically.
func (s *Scheduler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot completely and swaps it in only on success.
func (s *Scheduler) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current counters with derived fields recomputed.
func (s *Scheduler) Stats() Stats {
	return Stats{}
}

// Task returns one task's state.
func (s *Scheduler) Task(id uint64) (TaskView, error) {
	return TaskView{}, errNotImplemented
}

// Lease returns one lease's state.
func (s *Scheduler) Lease(id uint64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// EffectivePriority reports a task's aged priority at the logical time now.
func (s *Scheduler) EffectivePriority(id uint64, now uint64) (int, error) {
	return 0, errNotImplemented
}
