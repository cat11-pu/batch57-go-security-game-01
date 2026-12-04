package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var (
	// ErrInvalidTask reports a blank task number.
	ErrInvalidTask = errors.New("DWG_TASK_INVALID: the task number is blank")
	// ErrInvalidWindow reports window bounds that are not usable: the opening
	// tick must be earlier than the closing tick and the grace must not be
	// negative.
	ErrInvalidWindow = errors.New("DWG_WINDOW_INVALID: the delivery window bounds are not usable")
	// ErrTaskExists reports a task number that already owns a delivery window.
	ErrTaskExists = errors.New("DWG_TASK_EXISTS: the task number already has a delivery window")
	// ErrTaskUnknown reports a task number that was never opened.
	ErrTaskUnknown = errors.New("DWG_TASK_UNKNOWN: the task number was never opened")
	// ErrTaskFinished reports a delivery attempt on a task that already ended.
	ErrTaskFinished = errors.New("DWG_TASK_FINISHED: the task already reached a final state")
	// ErrNotArrived reports an operation that needs an arrival record on a
	// task that has not arrived yet.
	ErrNotArrived = errors.New("DWG_NOT_ARRIVED: the task has no arrival record")
	// ErrInvalidCode reports a confirmation code binding with a blank field.
	ErrInvalidCode = errors.New("DWG_CODE_INVALID: the confirmation code binding is incomplete")
	// ErrCodeMismatch reports a code that is not bound to the task in question.
	ErrCodeMismatch = errors.New("DWG_CODE_MISMATCH: the confirmation code is not bound to this task")
	// ErrCodeUsed reports a redeemed code presented by a different task.
	ErrCodeUsed = errors.New("DWG_CODE_USED: the confirmation code was redeemed by another task")
	// ErrHaulUnknown reports a delivery point that is not the one bound to the
	// task.
	ErrHaulUnknown = errors.New("DWG_HAUL_UNKNOWN: the delivery point is not bound to this task")
	// ErrSealMismatch reports a cargo seal that differs from the bound seal.
	ErrSealMismatch = errors.New("DWG_SEAL_MISMATCH: the cargo seal does not match the bound seal")
	// ErrTooEarly reports a submission before the delivery window opened.
	ErrTooEarly = errors.New("DWG_TOO_EARLY: the delivery window has not opened")
	// ErrWindowClosed reports a submission after the window and its grace
	// segment are over.
	ErrWindowClosed = errors.New("DWG_WINDOW_CLOSED: the delivery window and its grace segment are over")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("DWG_SNAPSHOT_INVALID: the snapshot cannot be restored")
)

// DeliveryState is the outward state of one delivery task.
type DeliveryState string

// Delivery task states. A task starts scheduled, may wait for the window to
// open, becomes open, and ends delivered or failed.
const (
	DeliveryScheduled DeliveryState = "scheduled"
	DeliveryWaiting   DeliveryState = "waiting"
	DeliveryOpen      DeliveryState = "open"
	DeliveryDelivered DeliveryState = "delivered"
	DeliveryFailed    DeliveryState = "failed"
)

// DeliveryResult is the record of one successful delivery. A repeated
// submission of the same code returns the first record unchanged.
type DeliveryResult struct {
	TaskID        string
	Code          string
	HaulID        string
	Seal          string
	DeliveredTick int
	State         DeliveryState
}

// GateStats aggregates the counters of one delivery gate. Counters only grow
// and are carried across snapshot and restore.
type GateStats struct {
	Tasks     int
	Waiting   int
	Open      int
	Delivered int
	Failed    int
	Rejected  int
}

// taskWindow is the gate-private progress record of one delivery task.
type taskWindow struct {
	taskID      string
	openTick    int
	closeTick   int
	graceTicks  int
	arrivalTick int
	arrived     bool
	state       DeliveryState
	haulID      string
	seal        string
	hasBinding  bool
}

// dropCode is one one-time confirmation code and its binding to a task, a
// delivery point and a cargo seal.
type dropCode struct {
	code          string
	taskID        string
	haulID        string
	seal          string
	used          bool
	usedTask      string
	deliveredTick int
}

// DeliveryWindowGate manages logic-tick delivery windows, one-time
// confirmation codes and the delivery state of every task.
type DeliveryWindowGate struct {
	mu          sync.Mutex
	currentTick int
	tasks       map[string]*taskWindow
	codes       map[string]*dropCode
	stats       GateStats
}

// NewDeliveryWindowGate creates an empty delivery gate.
func NewDeliveryWindowGate() *DeliveryWindowGate {
	return &DeliveryWindowGate{
		tasks: map[string]*taskWindow{},
		codes: map[string]*dropCode{},
	}
}

// OpenTask opens the delivery window of a task. A task number is opened once;
// reopening it keeps the first window and is rejected.
func (g *DeliveryWindowGate) OpenTask(taskID string, openTick, closeTick, graceTicks int) error {
	if taskID == "" {
		return ErrInvalidTask
	}
	if openTick >= closeTick || graceTicks < 0 {
		return ErrInvalidWindow
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.tasks[taskID]; ok {
		return ErrTaskExists
	}
	g.tasks[taskID] = &taskWindow{
		taskID:     taskID,
		openTick:   openTick,
		closeTick:  closeTick,
		graceTicks: graceTicks,
		state:      DeliveryScheduled,
	}
	g.stats.Tasks++
	return nil
}

// AttachCode binds one confirmation code to a task, a delivery point and a
// cargo seal. Every code binding of a task must agree on the delivery point
// and the seal.
func (g *DeliveryWindowGate) AttachCode(taskID, code, haulID, seal string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	task, ok := g.tasks[taskID]
	if !ok {
		return ErrTaskUnknown
	}
	if code == "" || haulID == "" || seal == "" {
		return ErrInvalidCode
	}
	if existing, ok := g.codes[code]; ok {
		if existing.taskID != taskID {
			return ErrCodeMismatch
		}
		if existing.haulID != haulID || task.haulID != haulID {
			return ErrHaulUnknown
		}
		if existing.seal != seal || task.seal != seal {
			return ErrSealMismatch
		}
		return nil
	}
	if task.hasBinding {
		if haulID != task.haulID {
			return ErrHaulUnknown
		}
		if seal != task.seal {
			return ErrSealMismatch
		}
	}
	g.codes[code] = &dropCode{
		code:   code,
		taskID: taskID,
		haulID: haulID,
		seal:   seal,
	}
	task.haulID = haulID
	task.seal = seal
	task.hasBinding = true
	return nil
}

// Arrive records the tick at which a player reaches the delivery point.
func (g *DeliveryWindowGate) Arrive(taskID string, tick int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	task, ok := g.tasks[taskID]
	if !ok {
		return ErrTaskUnknown
	}
	if task.state == DeliveryDelivered || task.state == DeliveryFailed {
		return ErrTaskFinished
	}
	if task.arrived {
		return nil
	}
	task.arrived = true
	task.arrivalTick = tick
	if tick < task.openTick {
		task.state = DeliveryWaiting
		g.stats.Waiting++
	} else {
		task.state = DeliveryOpen
		g.stats.Open++
	}
	return nil
}

// TickWindow advances the logical tick of the gate. Ticks never move backward
// and repeating the current tick changes nothing.
func (g *DeliveryWindowGate) TickWindow(tick int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if tick <= g.currentTick {
		return
	}
	g.currentTick = tick
	for _, task := range g.tasks {
		if task.state == DeliveryDelivered || task.state == DeliveryFailed {
			continue
		}
		if task.state == DeliveryWaiting && tick >= task.openTick {
			task.state = DeliveryOpen
			g.stats.Open++
		}
		if task.state == DeliveryOpen && tick > task.closeTick+task.graceTicks {
			task.state = DeliveryFailed
			g.stats.Failed++
		}
	}
}

// SubmitCode redeems a confirmation code for one task. A successful
// submission and the task transition happen together.
func (g *DeliveryWindowGate) SubmitCode(taskID, code string, tick int) (DeliveryResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	task, ok := g.tasks[taskID]
	if !ok {
		g.stats.Rejected++
		return DeliveryResult{}, ErrTaskUnknown
	}

	// A delivered task only replays its first delivery; the same code repeats
	// the original result idempotently, any other attempt is rejected.
	if task.state == DeliveryDelivered {
		if existing, ok := g.codes[code]; ok && existing.used && existing.taskID == taskID {
			return g.deliveryResult(existing), nil
		}
		g.stats.Rejected++
		return DeliveryResult{}, ErrTaskFinished
	}

	if !task.arrived {
		g.stats.Rejected++
		return DeliveryResult{}, ErrNotArrived
	}
	if tick < task.openTick {
		g.stats.Rejected++
		return DeliveryResult{}, ErrTooEarly
	}
	if tick > task.closeTick+task.graceTicks {
		g.stats.Rejected++
		return DeliveryResult{}, ErrWindowClosed
	}
	if task.state == DeliveryFailed {
		g.stats.Rejected++
		return DeliveryResult{}, ErrTaskFinished
	}

	entry, ok := g.codes[code]
	if !ok {
		g.stats.Rejected++
		return DeliveryResult{}, ErrCodeMismatch
	}
	if entry.used {
		g.stats.Rejected++
		return DeliveryResult{}, ErrCodeUsed
	}
	if entry.taskID != taskID {
		g.stats.Rejected++
		return DeliveryResult{}, ErrCodeMismatch
	}
	if entry.haulID != task.haulID {
		g.stats.Rejected++
		return DeliveryResult{}, ErrHaulUnknown
	}
	if entry.seal != task.seal {
		g.stats.Rejected++
		return DeliveryResult{}, ErrSealMismatch
	}

	// Redeem the code and move the task to its final state together while the
	// gate lock is held, so no half-redeemed state can ever be observed.
	entry.used = true
	entry.usedTask = taskID
	entry.deliveredTick = tick
	task.state = DeliveryDelivered
	g.stats.Delivered++
	return g.deliveryResult(entry), nil
}

// DeliveryState reports the current state of one delivery task.
func (g *DeliveryWindowGate) DeliveryState(taskID string) (DeliveryState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	task, ok := g.tasks[taskID]
	if !ok {
		return "", ErrTaskUnknown
	}
	return task.state, nil
}

// GraceLeft reports how many grace ticks remain for a task. Tasks that never
// arrived and tasks that already ended report zero.
func (g *DeliveryWindowGate) GraceLeft(taskID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	task, ok := g.tasks[taskID]
	if !ok {
		return 0, ErrTaskUnknown
	}
	if !task.arrived || task.state == DeliveryDelivered || task.state == DeliveryFailed {
		return 0, nil
	}
	tick := g.currentTick
	if tick <= task.closeTick {
		return task.graceTicks, nil
	}
	left := task.closeTick + task.graceTicks + 1 - tick
	if left < 0 {
		return 0, nil
	}
	return left, nil
}

// FailTask moves an unfinished, arrived task to the failed state. Repeated
// calls are idempotent and a task without an arrival record is not failed.
func (g *DeliveryWindowGate) FailTask(taskID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	task, ok := g.tasks[taskID]
	if !ok {
		return ErrTaskUnknown
	}
	if task.state == DeliveryDelivered || task.state == DeliveryFailed {
		return nil
	}
	if !task.arrived {
		return ErrNotArrived
	}
	task.state = DeliveryFailed
	g.stats.Failed++
	return nil
}

// deliveryResult builds the outward record of a redeemed code. The caller
// must hold the gate lock.
func (g *DeliveryWindowGate) deliveryResult(entry *dropCode) DeliveryResult {
	return DeliveryResult{
		TaskID:        entry.taskID,
		Code:          entry.code,
		HaulID:        entry.haulID,
		Seal:          entry.seal,
		DeliveredTick: entry.deliveredTick,
		State:         DeliveryDelivered,
	}
}

// snapshotTask is the serialized form of one task window.
type snapshotTask struct {
	TaskID      string        `json:"task_id"`
	OpenTick    int           `json:"open_tick"`
	CloseTick   int           `json:"close_tick"`
	GraceTicks  int           `json:"grace_ticks"`
	ArrivalTick int           `json:"arrival_tick"`
	Arrived     bool          `json:"arrived"`
	State       DeliveryState `json:"state"`
	HaulID      string        `json:"haul_id"`
	Seal        string        `json:"seal"`
	HasBinding  bool          `json:"has_binding"`
}

// snapshotCode is the serialized form of one confirmation code.
type snapshotCode struct {
	Code          string `json:"code"`
	TaskID        string `json:"task_id"`
	HaulID        string `json:"haul_id"`
	Seal          string `json:"seal"`
	Used          bool   `json:"used"`
	UsedTask      string `json:"used_task"`
	DeliveredTick int    `json:"delivered_tick"`
}

// snapshotPayload is the full portable state of the gate.
type snapshotPayload struct {
	Format      string         `json:"format"`
	CurrentTick int            `json:"current_tick"`
	Tasks       []snapshotTask `json:"tasks"`
	Codes       []snapshotCode `json:"codes"`
	Stats       GateStats      `json:"stats"`
}

const snapshotFormat = "delivery-window-gate-v1"

// Snapshot serializes the windows, arrival records, code states and counters
// of the gate.
func (g *DeliveryWindowGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	payload := snapshotPayload{
		Format:      snapshotFormat,
		CurrentTick: g.currentTick,
		Tasks:       make([]snapshotTask, 0, len(g.tasks)),
		Codes:       make([]snapshotCode, 0, len(g.codes)),
		Stats:       g.stats,
	}
	for _, task := range g.tasks {
		payload.Tasks = append(payload.Tasks, snapshotTask{
			TaskID:      task.taskID,
			OpenTick:    task.openTick,
			CloseTick:   task.closeTick,
			GraceTicks:  task.graceTicks,
			ArrivalTick: task.arrivalTick,
			Arrived:     task.arrived,
			State:       task.state,
			HaulID:      task.haulID,
			Seal:        task.seal,
			HasBinding:  task.hasBinding,
		})
	}
	for _, entry := range g.codes {
		payload.Codes = append(payload.Codes, snapshotCode{
			Code:          entry.code,
			TaskID:        entry.taskID,
			HaulID:        entry.haulID,
			Seal:          entry.seal,
			Used:          entry.used,
			UsedTask:      entry.usedTask,
			DeliveredTick: entry.deliveredTick,
		})
	}
	return json.Marshal(payload)
}

// Restore replaces the gate state with snapshot content. Invalid data leaves
// the current state untouched.
func (g *DeliveryWindowGate) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Format != snapshotFormat || len(payload.Tasks) == 0 {
		return ErrInvalidSnapshot
	}

	tasks := make(map[string]*taskWindow, len(payload.Tasks))
	for _, item := range payload.Tasks {
		if item.TaskID == "" || item.OpenTick >= item.CloseTick || item.GraceTicks < 0 {
			return ErrInvalidSnapshot
		}
		switch item.State {
		case DeliveryScheduled, DeliveryWaiting, DeliveryOpen, DeliveryDelivered, DeliveryFailed:
		default:
			return ErrInvalidSnapshot
		}
		if _, exists := tasks[item.TaskID]; exists {
			return ErrInvalidSnapshot
		}
		tasks[item.TaskID] = &taskWindow{
			taskID:      item.TaskID,
			openTick:    item.OpenTick,
			closeTick:   item.CloseTick,
			graceTicks:  item.GraceTicks,
			arrivalTick: item.ArrivalTick,
			arrived:     item.Arrived,
			state:       item.State,
			haulID:      item.HaulID,
			seal:        item.Seal,
			hasBinding:  item.HasBinding,
		}
	}

	codes := make(map[string]*dropCode, len(payload.Codes))
	for _, item := range payload.Codes {
		if item.Code == "" || item.TaskID == "" || item.HaulID == "" || item.Seal == "" {
			return ErrInvalidSnapshot
		}
		task, ok := tasks[item.TaskID]
		if !ok {
			return ErrInvalidSnapshot
		}
		if item.HaulID != task.haulID || item.Seal != task.seal {
			return ErrInvalidSnapshot
		}
		if _, exists := codes[item.Code]; exists {
			return ErrInvalidSnapshot
		}
		if item.Used && (item.UsedTask != item.TaskID || item.DeliveredTick == 0) {
			return ErrInvalidSnapshot
		}
		codes[item.Code] = &dropCode{
			code:          item.Code,
			taskID:        item.TaskID,
			haulID:        item.HaulID,
			seal:          item.Seal,
			used:          item.Used,
			usedTask:      item.UsedTask,
			deliveredTick: item.DeliveredTick,
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.currentTick = payload.CurrentTick
	g.tasks = tasks
	g.codes = codes
	g.stats = payload.Stats
	return nil
}

// Stats reports the counters of the gate.
func (g *DeliveryWindowGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}
