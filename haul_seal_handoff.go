package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Error codes of the haul seal handoff module.
var (
	// ErrLegOrder reports an unregistered task, an out-of-range leg number or a
	// leg advance that skips a leg.
	ErrLegOrder = errors.New("HSH_LEG_ORDER: the task or the leg number is out of order")
	// ErrLegClosed reports a leg that no longer accepts the requested step:
	// sealed twice, started twice or started after its handoff.
	ErrLegClosed = errors.New("HSH_LEG_CLOSED: the leg no longer accepts this operation")
	// ErrSealDuplicate reports a seal number already used by another leg of the
	// same task.
	ErrSealDuplicate = errors.New("HSH_SEAL_DUPLICATE: the seal number is already used inside the task")
	// ErrSealMismatch reports an observed seal number that differs from the
	// registered one.
	ErrSealMismatch = errors.New("HSH_SEAL_MISMATCH: the observed seal number does not match the registration")
	// ErrSealBroken reports a broken seal.
	ErrSealBroken = errors.New("HSH_SEAL_BROKEN: the seal is broken")
	// ErrSingleConfirm reports a handoff that still waits for the second party.
	ErrSingleConfirm = errors.New("HSH_SINGLE_CONFIRM: only one party confirmed the handoff")
	// ErrSealMissing reports a leg without a registered seal.
	ErrSealMissing = errors.New("HSH_SEAL_MISSING: the leg has no registered seal")
	// ErrPartyInvalid reports a blank party or a third party on one handoff.
	ErrPartyInvalid = errors.New("HSH_PARTY_INVALID: a handoff takes exactly two parties")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("HSH_SNAPSHOT_INVALID: the snapshot cannot be restored")
)

// Leg phases. A leg starts pending, runs, waits for its handoff and ends handed
// off; a broken or mismatched seal sends it to review instead.
const (
	LegPending   = "pending"
	LegInTransit = "in_transit"
	LegAwaiting  = "awaiting_handoff"
	LegHandedOff = "handed_off"
	LegInReview  = "in_review"
)

// Seal status values. A leg without a registered seal reports unsealed.
const (
	SealUnsealed = "unsealed"
	SealIntact   = "intact"
	SealBroken   = "broken"
	SealMismatch = "mismatch"
)

// SealState is the registered seal of one leg together with the seal observed
// when the leg arrived at its handoff point.
type SealState struct {
	TaskID       string
	Leg          int
	SealNo       string
	Sealer       string
	Status       string
	ObservedSeal string
	SealedTick   int64
	ObservedTick int64
}

// TransferRecord is the handoff record of one leg. Tick is the tick of the
// first confirmation, Parties holds the distinct confirming parties in arrival
// order and Completed turns true once both parties confirmed.
type TransferRecord struct {
	TaskID    string
	Leg       int
	SealNo    string
	Parties   []string
	Tick      int64
	Completed bool
}

// LegView is the read-only picture of one leg.
type LegView struct {
	TaskID              string
	CargoID             string
	Leg                 int
	Legs                int
	Phase               string
	Seal                SealState
	ConfirmationParties []string
	Transfer            TransferRecord
	HasTransfer         bool
	StartedTick         int64
	ArrivedTick         int64
	HandedOffTick       int64
}

// HandoffStats summarizes the tasks, legs and seal findings of one haul seal
// handoff.
type HandoffStats struct {
	Tasks          int
	Legs           int
	Sealed         int
	InTransit      int
	Awaiting       int
	HandedOff      int
	InReview       int
	Transfers      int
	SealBreaks     int
	SealMismatches int
}

// HaulSealHandoff keeps every haul task of the simulation, registers one seal
// per leg and moves each leg from pending to handed off through a two-party
// confirmation.
type HaulSealHandoff struct {
	mu    sync.RWMutex
	tasks map[string]*haulTask
}

// NewHaulSealHandoff creates an empty haul seal handoff.
func NewHaulSealHandoff() *HaulSealHandoff {
	return &HaulSealHandoff{tasks: make(map[string]*haulTask)}
}

// OpenTask registers a haul task with the given number of legs.
func (h *HaulSealHandoff) OpenTask(taskID, cargoID string, legs int) error {
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(cargoID) == "" || legs <= 0 {
		return ErrLegOrder
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.tasks == nil {
		h.tasks = make(map[string]*haulTask)
	}
	if _, exists := h.tasks[taskID]; exists {
		return ErrLegOrder
	}
	task := &haulTask{
		id:        taskID,
		cargoID:   cargoID,
		legs:      make([]*haulLeg, legs),
		sealIndex: make(map[string]struct{}),
	}
	for i := 0; i < legs; i++ {
		task.legs[i] = &haulLeg{
			number: i + 1,
			phase:  LegPending,
			seal: SealState{
				TaskID: taskID,
				Leg:    i + 1,
				Status: SealUnsealed,
			},
		}
	}
	h.tasks[taskID] = task
	return nil
}

// SealLeg registers the seal number and the sealer of one leg before the leg
// starts.
func (h *HaulSealHandoff) SealLeg(taskID string, leg int, sealNo, sealer string, tick int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	storedLeg, err := h.legLocked(taskID, leg)
	if err != nil {
		return err
	}
	if storedLeg.phase != LegPending || storedLeg.seal.SealNo != "" {
		return ErrLegClosed
	}
	if strings.TrimSpace(sealNo) == "" {
		return ErrSealMissing
	}
	if strings.TrimSpace(sealer) == "" {
		return ErrPartyInvalid
	}

	key := sealKey(sealNo)
	if _, exists := h.tasks[taskID].sealIndex[key]; exists {
		return ErrSealDuplicate
	}

	storedLeg.seal.SealNo = sealNo
	storedLeg.seal.Sealer = sealer
	storedLeg.seal.Status = SealIntact
	storedLeg.seal.SealedTick = tick
	storedLeg.seal.ObservedSeal = ""
	storedLeg.seal.ObservedTick = 0
	h.tasks[taskID].sealIndex[key] = struct{}{}
	return nil
}

// StartLeg starts the transport of one leg.
func (h *HaulSealHandoff) StartLeg(taskID string, leg int, tick int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	task, storedLeg, err := h.lookupLocked(taskID, leg)
	if err != nil {
		return err
	}
	if err := previousLegError(task, leg); err != nil {
		return err
	}
	if err := legFailure(storedLeg); err != nil {
		return err
	}

	switch storedLeg.phase {
	case LegPending:
	case LegAwaiting:
		if storedLeg.hasTransfer && storedLeg.transfer.Completed {
			return ErrLegClosed
		}
		return ErrSingleConfirm
	case LegInTransit, LegHandedOff:
		return ErrLegClosed
	default:
		return ErrLegOrder
	}

	if storedLeg.seal.SealNo == "" || storedLeg.seal.Status == SealUnsealed {
		return ErrSealMissing
	}
	if storedLeg.seal.Status != SealIntact {
		return statusError(storedLeg.seal.Status)
	}

	storedLeg.phase = LegInTransit
	storedLeg.startedTick = tick
	return nil
}

// ArriveLeg reports the seal observed at the handoff point of one leg and the
// state of the seal strip.
func (h *HaulSealHandoff) ArriveLeg(taskID string, leg int, observedSeal string, broken bool, tick int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	storedLeg, err := h.legLocked(taskID, leg)
	if err != nil {
		return err
	}
	if err := legFailure(storedLeg); err != nil {
		return err
	}
	if storedLeg.seal.SealNo == "" {
		return ErrSealMissing
	}

	switch storedLeg.phase {
	case LegInTransit:
	case LegPending:
		return ErrLegOrder
	case LegAwaiting, LegHandedOff:
		return ErrLegClosed
	default:
		return ErrLegOrder
	}

	storedLeg.seal.ObservedSeal = observedSeal
	storedLeg.seal.ObservedTick = tick
	storedLeg.arrivedTick = tick

	if !strings.EqualFold(storedLeg.seal.SealNo, observedSeal) {
		storedLeg.seal.Status = SealMismatch
		storedLeg.phase = LegInReview
		return ErrSealMismatch
	}
	if broken {
		storedLeg.seal.Status = SealBroken
		storedLeg.phase = LegInReview
		return ErrSealBroken
	}

	storedLeg.seal.Status = SealIntact
	storedLeg.phase = LegAwaiting
	return nil
}

// ConfirmHandoff records the confirmation of one party on the handoff of one
// leg and returns the handoff record of that leg.
func (h *HaulSealHandoff) ConfirmHandoff(taskID string, leg int, party, sealNo string, tick int64) (TransferRecord, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	storedLeg, err := h.legLocked(taskID, leg)
	if err != nil {
		return TransferRecord{}, err
	}
	if err := legFailure(storedLeg); err != nil {
		return TransferRecord{}, err
	}
	if storedLeg.phase == LegHandedOff {
		if !storedLeg.hasTransfer {
			return TransferRecord{}, ErrLegClosed
		}
		return cloneTransfer(storedLeg.transfer), nil
	}
	if storedLeg.phase != LegAwaiting {
		switch storedLeg.phase {
		case LegPending, LegInTransit:
			return TransferRecord{}, ErrLegOrder
		default:
			return TransferRecord{}, ErrLegClosed
		}
	}
	if storedLeg.seal.Status != SealIntact {
		return TransferRecord{}, statusError(storedLeg.seal.Status)
	}
	if strings.TrimSpace(party) == "" {
		return TransferRecord{}, ErrPartyInvalid
	}
	if !strings.EqualFold(storedLeg.seal.SealNo, sealNo) {
		storedLeg.seal.Status = SealMismatch
		storedLeg.seal.ObservedSeal = sealNo
		storedLeg.seal.ObservedTick = tick
		storedLeg.phase = LegInReview
		return TransferRecord{}, ErrSealMismatch
	}

	if storedLeg.hasTransfer {
		if storedLeg.transfer.Completed || containsParty(storedLeg.transfer.Parties, party) {
			return cloneTransfer(storedLeg.transfer), nil
		}
		if len(storedLeg.transfer.Parties) >= 2 {
			return TransferRecord{}, ErrPartyInvalid
		}
		storedLeg.transfer.Parties = append(storedLeg.transfer.Parties, party)
		if len(storedLeg.transfer.Parties) == 2 {
			storedLeg.transfer.Completed = true
			storedLeg.phase = LegHandedOff
			storedLeg.handedOffTick = tick
			h.openNextLegLocked(taskID, leg, tick)
		}
		return cloneTransfer(storedLeg.transfer), nil
	}

	storedLeg.transfer = TransferRecord{
		TaskID:  taskID,
		Leg:     leg,
		SealNo:  storedLeg.seal.SealNo,
		Parties: []string{party},
		Tick:    tick,
	}
	storedLeg.hasTransfer = true
	return cloneTransfer(storedLeg.transfer), nil
}

// InspectSeal reports the registered seal of one leg.
func (h *HaulSealHandoff) InspectSeal(taskID string, leg int) (SealState, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	storedLeg, err := h.legLocked(taskID, leg)
	if err != nil {
		return SealState{}, err
	}
	if storedLeg.seal.SealNo == "" {
		return SealState{}, ErrSealMissing
	}
	return storedLeg.seal, nil
}

// NextLeg opens the leg that follows the handed off leg.
func (h *HaulSealHandoff) NextLeg(taskID string, leg int, tick int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	task, storedLeg, err := h.lookupLocked(taskID, leg)
	if err != nil {
		return err
	}
	if err := legFailure(storedLeg); err != nil {
		return err
	}

	switch storedLeg.phase {
	case LegHandedOff:
	case LegAwaiting:
		if storedLeg.hasTransfer && storedLeg.transfer.Completed {
			return ErrLegClosed
		}
		return ErrSingleConfirm
	default:
		return ErrLegClosed
	}
	if leg >= len(task.legs) {
		return ErrLegClosed
	}

	next := task.legs[leg]
	if next.phase != LegPending {
		return ErrLegClosed
	}
	if next.seal.SealNo == "" || next.seal.Status == SealUnsealed {
		return ErrSealMissing
	}
	if next.seal.Status != SealIntact {
		return statusError(next.seal.Status)
	}

	next.phase = LegInTransit
	next.startedTick = tick
	return nil
}

// QueryLeg reports the state of one leg.
func (h *HaulSealHandoff) QueryLeg(taskID string, leg int) (LegView, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	task, storedLeg, err := h.lookupLocked(taskID, leg)
	if err != nil {
		return LegView{}, err
	}

	view := LegView{
		TaskID:        task.id,
		CargoID:       task.cargoID,
		Leg:           storedLeg.number,
		Legs:          len(task.legs),
		Phase:         storedLeg.phase,
		Seal:          storedLeg.seal,
		StartedTick:   storedLeg.startedTick,
		ArrivedTick:   storedLeg.arrivedTick,
		HandedOffTick: storedLeg.handedOffTick,
		HasTransfer:   storedLeg.hasTransfer,
	}
	if storedLeg.hasTransfer {
		view.Transfer = cloneTransfer(storedLeg.transfer)
		view.ConfirmationParties = cloneParties(storedLeg.transfer.Parties)
	} else {
		view.ConfirmationParties = []string{}
	}
	return view, nil
}

// Snapshot serializes every task, leg, seal and confirmation.
func (h *HaulSealHandoff) Snapshot() ([]byte, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	ids := make([]string, 0, len(h.tasks))
	for id := range h.tasks {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	snapshot := haulSnapshot{
		Version: 1,
		Tasks:   make([]haulTaskSnapshot, 0, len(ids)),
	}
	for _, id := range ids {
		task := h.tasks[id]
		taskSnapshot := haulTaskSnapshot{
			TaskID:   task.id,
			CargoID:  task.cargoID,
			Legs:     len(task.legs),
			LegState: make([]haulLegSnapshot, 0, len(task.legs)),
		}
		for _, storedLeg := range task.legs {
			legSnapshot := haulLegSnapshot{
				Leg:           storedLeg.number,
				Phase:         storedLeg.phase,
				Seal:          cloneSealSnapshot(storedLeg.seal),
				StartedTick:   storedLeg.startedTick,
				ArrivedTick:   storedLeg.arrivedTick,
				HandedOffTick: storedLeg.handedOffTick,
			}
			if storedLeg.hasTransfer {
				transfer := cloneTransfer(storedLeg.transfer)
				legSnapshot.Transfer = &haulTransferSnapshot{
					SealNo:    transfer.SealNo,
					Parties:   cloneParties(transfer.Parties),
					Tick:      transfer.Tick,
					Completed: transfer.Completed,
				}
			}
			taskSnapshot.LegState = append(taskSnapshot.LegState, legSnapshot)
		}
		snapshot.Tasks = append(snapshot.Tasks, taskSnapshot)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the state with the snapshot content.
func (h *HaulSealHandoff) Restore(data []byte) error {
	var snapshot haulSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != 1 {
		return ErrInvalidSnapshot
	}

	restored := make(map[string]*haulTask, len(snapshot.Tasks))
	for _, taskSnapshot := range snapshot.Tasks {
		if strings.TrimSpace(taskSnapshot.TaskID) == "" || strings.TrimSpace(taskSnapshot.CargoID) == "" || taskSnapshot.Legs <= 0 {
			return ErrInvalidSnapshot
		}
		if _, exists := restored[taskSnapshot.TaskID]; exists {
			return ErrInvalidSnapshot
		}
		if len(taskSnapshot.LegState) != taskSnapshot.Legs {
			return ErrInvalidSnapshot
		}

		task := &haulTask{
			id:        taskSnapshot.TaskID,
			cargoID:   taskSnapshot.CargoID,
			legs:      make([]*haulLeg, 0, taskSnapshot.Legs),
			sealIndex: make(map[string]struct{}),
		}
		for i, legSnapshot := range taskSnapshot.LegState {
			if legSnapshot.Leg != i+1 || !validPhase(legSnapshot.Phase) {
				return ErrInvalidSnapshot
			}
			storedLeg := &haulLeg{
				number: i + 1,
				phase:  legSnapshot.Phase,
				seal: SealState{
					TaskID:       task.id,
					Leg:          i + 1,
					SealNo:       legSnapshot.Seal.SealNo,
					Sealer:       legSnapshot.Seal.Sealer,
					Status:       legSnapshot.Seal.Status,
					ObservedSeal: legSnapshot.Seal.ObservedSeal,
					SealedTick:   legSnapshot.Seal.SealedTick,
					ObservedTick: legSnapshot.Seal.ObservedTick,
				},
				startedTick:   legSnapshot.StartedTick,
				arrivedTick:   legSnapshot.ArrivedTick,
				handedOffTick: legSnapshot.HandedOffTick,
			}
			if storedLeg.seal.SealNo == "" {
				if storedLeg.seal.Status != SealUnsealed {
					return ErrInvalidSnapshot
				}
			} else {
				if !validSealedStatus(storedLeg.seal.Status) || strings.TrimSpace(storedLeg.seal.Sealer) == "" {
					return ErrInvalidSnapshot
				}
				key := sealKey(storedLeg.seal.SealNo)
				if _, exists := task.sealIndex[key]; exists {
					return ErrInvalidSnapshot
				}
				task.sealIndex[key] = struct{}{}
			}

			if legSnapshot.Transfer != nil {
				if err := validTransfer(storedLeg, legSnapshot.Transfer); err != nil {
					return ErrInvalidSnapshot
				}
				storedLeg.hasTransfer = true
				storedLeg.transfer = TransferRecord{
					TaskID:    task.id,
					Leg:       i + 1,
					SealNo:    storedLeg.seal.SealNo,
					Parties:   cloneParties(legSnapshot.Transfer.Parties),
					Tick:      legSnapshot.Transfer.Tick,
					Completed: legSnapshot.Transfer.Completed,
				}
			}
			if !validPhaseState(storedLeg) {
				return ErrInvalidSnapshot
			}
			task.legs = append(task.legs, storedLeg)
		}
		restored[taskSnapshot.TaskID] = task
	}

	h.mu.Lock()
	h.tasks = restored
	h.mu.Unlock()
	return nil
}

// Stats summarizes tasks, legs, seal findings and handoffs.
func (h *HaulSealHandoff) Stats() HandoffStats {
	h.mu.RLock()
	defer h.mu.RUnlock()

	stats := HandoffStats{Tasks: len(h.tasks)}
	for _, task := range h.tasks {
		stats.Legs += len(task.legs)
		for _, storedLeg := range task.legs {
			if storedLeg.seal.SealNo != "" {
				stats.Sealed++
			}
			switch storedLeg.phase {
			case LegInTransit:
				stats.InTransit++
			case LegAwaiting:
				stats.Awaiting++
			case LegHandedOff:
				stats.HandedOff++
			case LegInReview:
				stats.InReview++
			}
			if storedLeg.hasTransfer {
				stats.Transfers++
			}
			switch storedLeg.seal.Status {
			case SealBroken:
				stats.SealBreaks++
			case SealMismatch:
				stats.SealMismatches++
			}
		}
	}
	return stats
}

type haulTask struct {
	id        string
	cargoID   string
	legs      []*haulLeg
	sealIndex map[string]struct{}
}

type haulLeg struct {
	number        int
	phase         string
	seal          SealState
	hasTransfer   bool
	transfer      TransferRecord
	startedTick   int64
	arrivedTick   int64
	handedOffTick int64
}

type haulSnapshot struct {
	Version int                `json:"version"`
	Tasks   []haulTaskSnapshot `json:"tasks"`
}

type haulTaskSnapshot struct {
	TaskID   string            `json:"task_id"`
	CargoID  string            `json:"cargo_id"`
	Legs     int               `json:"legs"`
	LegState []haulLegSnapshot `json:"leg_states"`
}

type haulLegSnapshot struct {
	Leg           int                   `json:"leg"`
	Phase         string                `json:"phase"`
	Seal          haulSealSnapshot      `json:"seal"`
	Transfer      *haulTransferSnapshot `json:"transfer,omitempty"`
	StartedTick   int64                 `json:"started_tick"`
	ArrivedTick   int64                 `json:"arrived_tick"`
	HandedOffTick int64                 `json:"handed_off_tick"`
}

type haulSealSnapshot struct {
	SealNo       string `json:"seal_no"`
	Sealer       string `json:"sealer"`
	Status       string `json:"status"`
	ObservedSeal string `json:"observed_seal"`
	SealedTick   int64  `json:"sealed_tick"`
	ObservedTick int64  `json:"observed_tick"`
}

type haulTransferSnapshot struct {
	SealNo    string   `json:"seal_no"`
	Parties   []string `json:"parties"`
	Tick      int64    `json:"tick"`
	Completed bool     `json:"completed"`
}

func (h *HaulSealHandoff) lookupLocked(taskID string, leg int) (*haulTask, *haulLeg, error) {
	task, exists := h.tasks[taskID]
	if !exists || leg < 1 || leg > len(task.legs) {
		return nil, nil, ErrLegOrder
	}
	return task, task.legs[leg-1], nil
}

func (h *HaulSealHandoff) legLocked(taskID string, leg int) (*haulLeg, error) {
	_, storedLeg, err := h.lookupLocked(taskID, leg)
	return storedLeg, err
}

func (h *HaulSealHandoff) openNextLegLocked(taskID string, leg int, tick int64) {
	task := h.tasks[taskID]
	if leg >= len(task.legs) {
		return
	}
	next := task.legs[leg]
	if next.phase != LegPending || next.seal.SealNo == "" || next.seal.Status != SealIntact {
		return
	}
	next.phase = LegInTransit
	next.startedTick = tick
}

func previousLegError(task *haulTask, leg int) error {
	if leg == 1 {
		return nil
	}
	previous := task.legs[leg-2]
	if err := legFailure(previous); err != nil {
		return err
	}
	switch previous.phase {
	case LegHandedOff:
		return nil
	case LegAwaiting:
		if previous.hasTransfer && previous.transfer.Completed {
			return nil
		}
		return ErrSingleConfirm
	default:
		return ErrLegOrder
	}
}

func legFailure(storedLeg *haulLeg) error {
	if storedLeg.phase == LegInReview || storedLeg.seal.Status == SealMismatch || storedLeg.seal.Status == SealBroken {
		return statusError(storedLeg.seal.Status)
	}
	return nil
}

func statusError(status string) error {
	switch status {
	case SealMismatch:
		return ErrSealMismatch
	case SealBroken:
		return ErrSealBroken
	default:
		return ErrSealMissing
	}
}

func sealKey(sealNo string) string {
	return strings.ToLower(sealNo)
}

func containsParty(parties []string, party string) bool {
	for _, recorded := range parties {
		if recorded == party {
			return true
		}
	}
	return false
}

func cloneParties(parties []string) []string {
	if len(parties) == 0 {
		return []string{}
	}
	cloned := make([]string, len(parties))
	copy(cloned, parties)
	return cloned
}

func cloneTransfer(transfer TransferRecord) TransferRecord {
	transfer.Parties = cloneParties(transfer.Parties)
	return transfer
}

func cloneSealSnapshot(seal SealState) haulSealSnapshot {
	return haulSealSnapshot{
		SealNo:       seal.SealNo,
		Sealer:       seal.Sealer,
		Status:       seal.Status,
		ObservedSeal: seal.ObservedSeal,
		SealedTick:   seal.SealedTick,
		ObservedTick: seal.ObservedTick,
	}
}

func validPhase(phase string) bool {
	switch phase {
	case LegPending, LegInTransit, LegAwaiting, LegHandedOff, LegInReview:
		return true
	default:
		return false
	}
}

func validSealedStatus(status string) bool {
	switch status {
	case SealIntact, SealBroken, SealMismatch:
		return true
	default:
		return false
	}
}

func validTransfer(storedLeg *haulLeg, transfer *haulTransferSnapshot) error {
	if storedLeg.seal.SealNo == "" || !strings.EqualFold(storedLeg.seal.SealNo, transfer.SealNo) {
		return ErrInvalidSnapshot
	}
	if len(transfer.Parties) == 0 || len(transfer.Parties) > 2 {
		return ErrInvalidSnapshot
	}
	for i, party := range transfer.Parties {
		if strings.TrimSpace(party) == "" {
			return ErrInvalidSnapshot
		}
		for j := 0; j < i; j++ {
			if transfer.Parties[j] == party {
				return ErrInvalidSnapshot
			}
		}
	}
	if transfer.Completed != (len(transfer.Parties) == 2) {
		return ErrInvalidSnapshot
	}
	return nil
}

func validPhaseState(storedLeg *haulLeg) bool {
	if storedLeg.phase == LegHandedOff {
		return storedLeg.hasTransfer && storedLeg.transfer.Completed && storedLeg.seal.Status == SealIntact
	}
	if storedLeg.phase == LegAwaiting {
		return storedLeg.seal.Status == SealIntact && (!storedLeg.hasTransfer || !storedLeg.transfer.Completed)
	}
	if storedLeg.phase == LegPending || storedLeg.phase == LegInTransit {
		return !storedLeg.hasTransfer
	}
	if storedLeg.phase == LegInReview {
		return storedLeg.seal.Status == SealBroken || storedLeg.seal.Status == SealMismatch
	}
	return false
}
