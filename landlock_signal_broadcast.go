package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

var (
	// ErrProcessNotFound reports an unknown sender or target, a process number
	// that is not positive, a blank domain, or a process that already exited.
	ErrProcessNotFound = errors.New("process not found")
	// ErrScopeDenied reports a target the sender may not reach inside its
	// signal scope. Its message is also the deny reason carried by a receipt.
	ErrScopeDenied = errors.New("signal scope denied")
	// ErrBatchExists reports a batch number already used by a different
	// broadcast.
	ErrBatchExists = errors.New("broadcast batch already used")
	// ErrBatchUnknown reports a Collect for a batch number that was never used.
	ErrBatchUnknown = errors.New("broadcast batch unknown")
	// ErrTargetExited reports a target that left before its delivery turn. Its
	// message is also the reason carried by an exited receipt.
	ErrTargetExited = errors.New("target already exited")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid broadcast snapshot")
)

// Receipt states. Every target slot of a used batch ends in exactly one of
// them; the three counters of a report always add up to the target count.
const (
	ReceiptDelivered = "delivered"
	ReceiptDenied    = "denied"
	ReceiptExited    = "exited"
)

// Reasons carried by a receipt and by CheckTarget.
const (
	ReasonAllowed         = "allowed"
	ReasonScopeDenied     = "signal scope denied"
	ReasonTargetExited    = "target already exited"
	ReasonProcessNotFound = "process not found"
)

// ScopeLayer is one restriction layer attached to a process inside a signal
// domain. A process only reaches targets whose layers it also carries.
type ScopeLayer struct {
	Name string
}

// BroadcastReceipt is the per-target outcome of one broadcast. It keeps the
// verdict taken before delivery together with the final target state.
type BroadcastReceipt struct {
	Target  int
	Allowed bool
	State   string
	Reason  string
}

// BroadcastReport is the verdict set and delivery receipt of one batch. The
// receipts follow the order of the targets given to the broadcast.
type BroadcastReport struct {
	Batch     uint64
	From      int
	Signal    int
	Targets   []int
	Delivered int
	Denied    int
	Exited    int
	Receipts  []BroadcastReceipt
}

// BroadcastStats summarizes the live processes, used batch numbers and
// cumulative delivery counters of one scope.
type BroadcastStats struct {
	Processes int
	Batches   int
	Delivered int
	Denied    int
	Exited    int
}

// ProcessRecord is one process inside a snapshot.
type ProcessRecord struct {
	PID    int
	Domain string
	Layers []string
	Exited bool
}

// BatchRecord is one used batch number inside a snapshot.
type BatchRecord struct {
	Batch     uint64
	From      int
	Signal    int
	Targets   []int
	Receipts  []BroadcastReceipt
	Delivered int
	Denied    int
	Exited    int
}

// ScopeSnapshot is the serialized state of one broadcast scope: registered
// processes, used batch numbers with their verdict sets, and the cumulative
// delivery counters.
type ScopeSnapshot struct {
	Processes []ProcessRecord
	Batches   []BatchRecord
	Delivered int
	Denied    int
	Exited    int
}

// BroadcastSignalScope keeps signal domains, process scope layers and the
// per-batch broadcast verdict sets of one sandbox.
type BroadcastSignalScope struct {
	mu sync.RWMutex

	processes    map[int]*ProcessRecord
	processOrder []int

	batches    map[uint64]*BatchRecord
	batchOrder []uint64
}

// NewBroadcastSignalScope creates an empty scope.
func NewBroadcastSignalScope() *BroadcastSignalScope {
	return &BroadcastSignalScope{
		processes: make(map[int]*ProcessRecord),
		batches:   make(map[uint64]*BatchRecord),
	}
}

// CreateProcess registers one process under a signal domain.
func (s *BroadcastSignalScope) CreateProcess(pid int, domain string) error {
	if pid <= 0 || strings.TrimSpace(domain) == "" {
		return ErrProcessNotFound
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.processes[pid]; !exists {
		s.processOrder = append(s.processOrder, pid)
	}
	s.processes[pid] = &ProcessRecord{PID: pid, Domain: domain}
	return nil
}

// Restrict adds restriction layers to one process; a process only reaches
// targets whose layers it also carries.
func (s *BroadcastSignalScope) Restrict(pid int, layers []ScopeLayer) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.processes[pid]
	if !ok || record.Exited {
		return ErrProcessNotFound
	}
	for _, layer := range layers {
		record.Layers = append(record.Layers, layer.Name)
	}
	return nil
}

// Broadcast judges the whole target list first, then delivers each allowed
// target and returns the per-target receipt of the batch.
func (s *BroadcastSignalScope) Broadcast(from int, targets []int, sig int, batch uint64) (BroadcastReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if from <= 0 {
		return BroadcastReport{}, ErrProcessNotFound
	}
	sender, ok := s.processes[from]
	if !ok || sender.Exited {
		return BroadcastReport{}, ErrProcessNotFound
	}

	// Work on a private copy so caller mutation can never rewrite the verdict
	// set of a used batch.
	targetIDs := make([]int, len(targets))
	copy(targetIDs, targets)

	// Whole-batch identity check: every slot must name a live registered
	// process. An illegal or unknown target rejects the entire broadcast
	// before any verdict, receipt or batch record is produced.
	for _, pid := range targetIDs {
		if pid <= 0 {
			return BroadcastReport{}, ErrProcessNotFound
		}
		record, exists := s.processes[pid]
		if !exists || record.Exited {
			return BroadcastReport{}, ErrProcessNotFound
		}
	}

	// A used batch number is bound to its first broadcast request.
	if existing, used := s.batches[batch]; used {
		if sameBatchRequest(existing, from, sig, targetIDs) {
			return reportFromRecord(existing), nil
		}
		return BroadcastReport{}, ErrBatchExists
	}

	// Phase 1: judge the whole target list as one verdict set, in target
	// order. Phase 2: walk the verdicts in the same order and deliver each
	// item, classifying the final outcome.
	receipts := make([]BroadcastReceipt, len(targetIDs))
	var delivered, denied, exited int
	for i, pid := range targetIDs {
		allowed, reason := s.checkLocked(from, pid)
		receipt := s.receiptForSlotLocked(pid, allowed, reason)
		receipts[i] = receipt
		switch receipt.State {
		case ReceiptDelivered:
			delivered++
		case ReceiptDenied:
			denied++
		case ReceiptExited:
			exited++
		}
	}

	report := BroadcastReport{
		Batch:     batch,
		From:      from,
		Signal:    sig,
		Targets:   targetIDs,
		Delivered: delivered,
		Denied:    denied,
		Exited:    exited,
		Receipts:  receipts,
	}
	record := &BatchRecord{
		Batch:     batch,
		From:      from,
		Signal:    sig,
		Targets:   cloneInts(targetIDs),
		Receipts:  cloneReceipts(receipts),
		Delivered: delivered,
		Denied:    denied,
		Exited:    exited,
	}
	s.batches[batch] = record
	s.batchOrder = append(s.batchOrder, batch)

	return report, nil
}

// Collect returns the stored verdict set and receipts of one used batch.
func (s *BroadcastSignalScope) Collect(batch uint64) (BroadcastReport, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.batches[batch]
	if !ok {
		return BroadcastReport{}, ErrBatchUnknown
	}
	return reportFromRecord(record), nil
}

// CheckTarget reports whether from may signal to and why, without delivering.
func (s *BroadcastSignalScope) CheckTarget(from, to int) (bool, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.checkLocked(from, to)
}

// checkLocked evaluates the signal scope between two pids. The caller holds
// s.mu for reading or writing. A sender reaches a target only when both are
// live members of the same signal domain and the sender carries every
// restriction layer attached to the target.
func (s *BroadcastSignalScope) checkLocked(from, to int) (bool, string) {
	if from <= 0 || to <= 0 {
		return false, ReasonProcessNotFound
	}
	sender, ok := s.processes[from]
	if !ok || sender.Exited {
		return false, ReasonProcessNotFound
	}
	target, ok := s.processes[to]
	if !ok || target.Exited {
		return false, ReasonProcessNotFound
	}
	if sender.Domain != target.Domain {
		return false, ReasonScopeDenied
	}
	senderLayers := make(map[string]struct{}, len(sender.Layers))
	for _, name := range sender.Layers {
		senderLayers[name] = struct{}{}
	}
	for _, required := range target.Layers {
		if _, covered := senderLayers[required]; !covered {
			return false, ReasonScopeDenied
		}
	}
	return true, ReasonAllowed
}

// receiptForSlotLocked turns one whole-batch scope verdict into the final
// per-target receipt for its delivery turn. A scope denial stays denied; an
// allowed verdict becomes delivered unless the target has left by its
// delivery turn, in which case it is reported as exited (never merged into
// denied, and its slot remains part of the target total). The caller holds
// s.mu.
func (s *BroadcastSignalScope) receiptForSlotLocked(pid int, allowed bool, verdictReason string) BroadcastReceipt {
	receipt := BroadcastReceipt{Target: pid, Allowed: allowed}
	if !allowed {
		receipt.State = ReceiptDenied
		receipt.Reason = verdictReason
		return receipt
	}
	target := s.processes[pid]
	if target == nil || target.Exited {
		receipt.State = ReceiptExited
		receipt.Reason = ReasonTargetExited
		return receipt
	}
	receipt.State = ReceiptDelivered
	receipt.Reason = ReasonAllowed
	return receipt
}

// RemoveProcess marks one process as exited; later broadcasts classify it as
// exited instead of denying it.
func (s *BroadcastSignalScope) RemoveProcess(pid int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.processes[pid]
	if !ok || record.Exited {
		return ErrProcessNotFound
	}
	record.Exited = true
	return nil
}

// Pending reports how many targets of a batch still have no final receipt and
// whether the batch number was used at all.
func (s *BroadcastSignalScope) Pending(batch uint64) (int, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.batches[batch]
	if !ok {
		return 0, false
	}
	pending := 0
	for _, receipt := range record.Receipts {
		switch receipt.State {
		case ReceiptDelivered, ReceiptDenied, ReceiptExited:
			continue
		default:
			pending++
		}
	}
	return pending, true
}

// Snapshot serializes the processes, used batches, verdict sets and delivery
// counters of the scope.
func (s *BroadcastSignalScope) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snapshot := ScopeSnapshot{
		Processes: make([]ProcessRecord, 0, len(s.processOrder)),
		Batches:   make([]BatchRecord, 0, len(s.batchOrder)),
	}
	for _, pid := range s.processOrder {
		record := s.processes[pid]
		if record == nil {
			continue
		}
		snapshot.Processes = append(snapshot.Processes, ProcessRecord{
			PID:    record.PID,
			Domain: record.Domain,
			Layers: cloneStrings(record.Layers),
			Exited: record.Exited,
		})
	}
	for _, batch := range s.batchOrder {
		record := s.batches[batch]
		if record == nil {
			continue
		}
		snapshot.Batches = append(snapshot.Batches, BatchRecord{
			Batch:     record.Batch,
			From:      record.From,
			Signal:    record.Signal,
			Targets:   cloneInts(record.Targets),
			Receipts:  cloneReceipts(record.Receipts),
			Delivered: record.Delivered,
			Denied:    record.Denied,
			Exited:    record.Exited,
		})
		snapshot.Delivered += record.Delivered
		snapshot.Denied += record.Denied
		snapshot.Exited += record.Exited
	}
	return json.Marshal(snapshot)
}

// Restore replaces the scope state with the snapshot content.
func (s *BroadcastSignalScope) Restore(data []byte) error {
	var snapshot ScopeSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrInvalidSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	processes := make(map[int]*ProcessRecord, len(snapshot.Processes))
	processOrder := make([]int, 0, len(snapshot.Processes))
	for i := range snapshot.Processes {
		record := snapshot.Processes[i]
		record.Layers = cloneStrings(record.Layers)
		processes[record.PID] = &record
		processOrder = append(processOrder, record.PID)
	}

	batches := make(map[uint64]*BatchRecord, len(snapshot.Batches))
	batchOrder := make([]uint64, 0, len(snapshot.Batches))
	for i := range snapshot.Batches {
		record := snapshot.Batches[i]
		record.Targets = cloneInts(record.Targets)
		record.Receipts = cloneReceipts(record.Receipts)
		batches[record.Batch] = &record
		batchOrder = append(batchOrder, record.Batch)
	}

	s.processes = processes
	s.processOrder = processOrder
	s.batches = batches
	s.batchOrder = batchOrder
	return nil
}

// Stats summarizes live processes, used batches and delivery counters.
func (s *BroadcastSignalScope) Stats() BroadcastStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := BroadcastStats{Batches: len(s.batches)}
	for _, record := range s.processes {
		if !record.Exited {
			stats.Processes++
		}
	}
	for _, record := range s.batches {
		stats.Delivered += record.Delivered
		stats.Denied += record.Denied
		stats.Exited += record.Exited
	}
	return stats
}

// sameBatchRequest reports whether a stored batch record came from the same
// broadcast request as the replay call. Target order is significant because
// receipts are emitted in target order.
func sameBatchRequest(record *BatchRecord, from, sig int, targets []int) bool {
	if record.From != from || record.Signal != sig || len(record.Targets) != len(targets) {
		return false
	}
	for i, pid := range targets {
		if record.Targets[i] != pid {
			return false
		}
	}
	return true
}

// reportFromRecord builds a fresh report value with private slices so callers
// cannot mutate the stored verdict set through a returned report.
func reportFromRecord(record *BatchRecord) BroadcastReport {
	return BroadcastReport{
		Batch:     record.Batch,
		From:      record.From,
		Signal:    record.Signal,
		Targets:   cloneInts(record.Targets),
		Delivered: record.Delivered,
		Denied:    record.Denied,
		Exited:    record.Exited,
		Receipts:  cloneReceipts(record.Receipts),
	}
}

func cloneInts(in []int) []int {
	out := make([]int, len(in))
	copy(out, in)
	return out
}

func cloneStrings(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneReceipts(in []BroadcastReceipt) []BroadcastReceipt {
	out := make([]BroadcastReceipt, len(in))
	copy(out, in)
	return out
}

// validateSnapshot verifies that a decoded snapshot is self-consistent:
// per-batch counters must equal the receipt states and the top-level counters
// must equal the sum of the batch counters. It runs against a local value so a
// rejected restore never touches the live scope.
func validateSnapshot(snapshot *ScopeSnapshot) error {
	seenPIDs := make(map[int]struct{}, len(snapshot.Processes))
	for _, process := range snapshot.Processes {
		if process.PID <= 0 || strings.TrimSpace(process.Domain) == "" {
			return errors.New("invalid process record")
		}
		if _, duplicate := seenPIDs[process.PID]; duplicate {
			return errors.New("duplicate process record")
		}
		seenPIDs[process.PID] = struct{}{}
	}

	var totalDelivered, totalDenied, totalExited int
	seenBatches := make(map[uint64]struct{}, len(snapshot.Batches))
	for _, batch := range snapshot.Batches {
		if _, duplicate := seenBatches[batch.Batch]; duplicate {
			return errors.New("duplicate batch record")
		}
		seenBatches[batch.Batch] = struct{}{}

		if len(batch.Targets) != len(batch.Receipts) {
			return errors.New("target and receipt counts differ")
		}

		var delivered, denied, exited int
		for i, receipt := range batch.Receipts {
			if receipt.Target != batch.Targets[i] {
				return errors.New("receipt order does not match targets")
			}
			switch receipt.State {
			case ReceiptDelivered:
				delivered++
			case ReceiptDenied:
				denied++
			case ReceiptExited:
				exited++
			default:
				return errors.New("unknown receipt state")
			}
		}
		if batch.Delivered != delivered || batch.Denied != denied || batch.Exited != exited {
			return errors.New("batch counters do not match its receipts")
		}

		totalDelivered += delivered
		totalDenied += denied
		totalExited += exited
	}

	if snapshot.Delivered != totalDelivered || snapshot.Denied != totalDenied || snapshot.Exited != totalExited {
		return errors.New("snapshot counters do not match verdict sets")
	}
	return nil
}
