// Package task plans the retirement of audio buses. A bus that receives a
// removal request while voices are still bound keeps retiring until either
// the voices leave on their own or the drain deadline is reached; at the
// deadline the whole remaining voice set is moved to the bus fallback before
// the source bus is reclaimed. Deadlines count logical frames, never
// wall-clock time, and one snapshot preserves states, deadlines, bindings
// and pending migration plans.
package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrBusNotFound reports an unknown bus. Operations that target a bus
	// which has already been reclaimed report the same error.
	ErrBusNotFound = errors.New("bus not found")
	// ErrFallbackUnavailable reports that the fallback bus cannot accept a
	// whole-bus migration, either because no fallback was registered or
	// because the fallback is no longer active.
	ErrFallbackUnavailable = errors.New("fallback bus unavailable")
	// ErrDeadlineInvalid reports a drain deadline that is zero or negative.
	ErrDeadlineInvalid = errors.New("drain deadline invalid")
	// ErrMigrationFailed reports a whole-bus migration that was rolled back;
	// no voice moved in either direction.
	ErrMigrationFailed = errors.New("bus migration failed")
	// ErrBusActive reports an operation rejected because the bus is already
	// emptying and no longer accepts binding or deadline changes.
	ErrBusActive = errors.New("bus is not open for binding changes")
	// ErrVoiceNotFound reports an unbind of a voice that is not bound to the
	// bus, including any unbind against a reclaimed bus.
	ErrVoiceNotFound = errors.New("voice binding not found")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid drain planner snapshot")
	// ErrBusExists reports a duplicate bus registration.
	ErrBusExists = errors.New("bus already registered")
	// ErrInvalidBus reports a blank bus name or a fallback equal to the bus
	// itself.
	ErrInvalidBus = errors.New("invalid bus name or fallback")
	// ErrVoiceInvalid reports a blank voice identifier.
	ErrVoiceInvalid = errors.New("invalid voice id")
)

// DefaultDrainWindow is used when Config.DrainWindow is not positive.
const DefaultDrainWindow = 4

// DrainState is the lifecycle state of one bus. A bus starts active, moves
// to retiring when a removal request is accepted, passes through draining
// while a whole-bus migration is pending and finally becomes reclaimed. A
// rolled-back migration returns the bus to retiring.
type DrainState string

const (
	// StateActive is a bus that accepts new voices and removals.
	StateActive DrainState = "active"
	// StateRetiring is a bus whose removal was accepted; it keeps its
	// voices until they leave or the drain deadline is reached.
	StateRetiring DrainState = "retiring"
	// StateDraining is a bus whose remaining voices are about to be moved
	// to the fallback as one atomic set.
	StateDraining DrainState = "draining"
	// StateReclaimed is a bus that no longer holds voices. Its state stays
	// readable, but every mutation reports the bus as gone.
	StateReclaimed DrainState = "reclaimed"
)

// Drain event kinds. Every event names the bus, the logical frame and the
// number of bindings still attached to the bus at that frame.
const (
	// EventMigrationPlanned marks the frame a drain deadline was reached
	// with voices still bound; the bus enters draining.
	EventMigrationPlanned = "migration-planned"
	// EventMigrated marks the frame the planned whole-bus move committed.
	EventMigrated = "migrated"
	// EventMigrationRolledBack marks the frame a pending move was undone
	// because the fallback stopped being available.
	EventMigrationRolledBack = "migration-rolled-back"
	// EventMigrationBlocked marks the frame a drain deadline was reached
	// but no usable fallback existed; the bus stays retiring.
	EventMigrationBlocked = "migration-blocked"
	// EventReclaimed marks the frame a bus let go of its last binding or
	// finished a whole-bus migration.
	EventReclaimed = "reclaimed"
)

// Config tunes a planner. DrainWindow is the number of logical frames a bus
// may spend retiring before its drain deadline is reached.
type Config struct {
	DrainWindow int
}

// DrainEvent records one lifecycle step of one bus in one logical frame.
type DrainEvent struct {
	// Kind is one of the Event constants.
	Kind string
	// Bus is the bus the event belongs to.
	Bus string
	// Fallback is the fallback bus named by the event, when one applies.
	Fallback string
	// Tick is the logical frame the event was produced on.
	Tick int
	// Bindings is the number of bindings still attached to the bus at the
	// frame the event was produced.
	Bindings int
	// Voices lists the affected voice identifiers in ascending order.
	Voices []string
	// Reason carries the recorded cause of a blocked or rolled-back move.
	Reason string
}

// DrainStats summarizes the buses held by a planner.
type DrainStats struct {
	// Buses is the number of registered buses, reclaimed ones included.
	Buses int
	// Active counts buses that accept new voices.
	Active int
	// Retiring counts buses waiting for their bindings to drain.
	Retiring int
	// Draining counts buses with a pending whole-bus migration.
	Draining int
	// Reclaimed counts buses that already let go of every binding.
	Reclaimed int
	// Bindings is the number of voices currently bound across all buses.
	Bindings int
	// Migrations counts whole-bus moves that committed.
	Migrations int
	// Rollbacks counts whole-bus moves that were undone.
	Rollbacks int
	// Blocked counts drain deadlines that were reached without a usable
	// fallback.
	Blocked int
}

// migrationPlan is the frozen voice set of a pending whole-bus move.
type migrationPlan struct {
	target string
	voices []string
	tick   int
}

// bus is the mutable record of one registered bus.
type bus struct {
	name              string
	fallback          string
	state             DrainState
	window            int
	removeTick        int
	deadline          int
	deadlineAttempted bool
	voices            map[string]struct{}
	plan              *migrationPlan
	reason            string
}

// BusDrainPlanner tracks the lifecycle of audio buses: registration, removal
// requests, per-frame draining, whole-bus migration to the registered
// fallback and reclaiming.
type BusDrainPlanner struct {
	mu         sync.Mutex
	cfg        Config
	order      []string
	buses      map[string]*bus
	lastTick   int
	hasTick    bool
	migrations int
	rollbacks  int
	blocked    int
}

// NewBusDrainPlanner creates an empty planner. A non-positive drain window
// falls back to DefaultDrainWindow.
func NewBusDrainPlanner(cfg Config) *BusDrainPlanner {
	if cfg.DrainWindow <= 0 {
		cfg.DrainWindow = DefaultDrainWindow
	}
	return &BusDrainPlanner{cfg: cfg, buses: map[string]*bus{}}
}

// Register adds one bus under a unique name. The fallback may be empty, in
// which case the bus has no migration target; a named fallback must already
// be registered and must not be the bus itself. The fallback relation is
// fixed once the registration succeeds.
func (p *BusDrainPlanner) Register(name, fallback string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if strings.TrimSpace(name) == "" {
		return ErrInvalidBus
	}
	if _, ok := p.buses[name]; ok {
		return ErrBusExists
	}
	if fallback != "" {
		if fallback == name {
			return ErrInvalidBus
		}
		if _, ok := p.buses[fallback]; !ok {
			return ErrBusNotFound
		}
	}

	p.buses[name] = &bus{
		name:     name,
		fallback: fallback,
		state:    StateActive,
		window:   p.cfg.DrainWindow,
		voices:   map[string]struct{}{},
	}
	p.order = append(p.order, name)
	return nil
}

// RequestRemove accepts a removal request for an active bus, moves it to
// retiring and registers its drain deadline at the given logical frame. A
// repeated request against a retiring or draining bus changes nothing and
// does not reset the deadline; a reclaimed bus reports ErrBusNotFound.
func (p *BusDrainPlanner) RequestRemove(name string, tick int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	b, ok := p.buses[name]
	if !ok || b.state == StateReclaimed {
		return ErrBusNotFound
	}
	if b.state == StateRetiring || b.state == StateDraining {
		return nil
	}

	b.state = StateRetiring
	b.removeTick = tick
	b.deadline = tick + b.window
	b.deadlineAttempted = false
	b.reason = ""
	return nil
}

// Tick advances the planner to one logical frame and returns the lifecycle
// events produced by that frame. A frame number that is not greater than the
// last processed frame is ignored. Reaching a drain deadline with bindings
// still attached plans a whole-bus migration; the plan commits on the next
// processed frame.
func (p *BusDrainPlanner) Tick(tick int) ([]DrainEvent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.hasTick && tick <= p.lastTick {
		return []DrainEvent{}, nil
	}
	p.lastTick = tick
	p.hasTick = true

	var events []DrainEvent
	var firstErr error
	for _, name := range p.order {
		b := p.buses[name]
		switch b.state {
		case StateRetiring:
			if len(b.voices) == 0 {
				events = append(events, p.reclaim(b, tick))
				continue
			}
			if b.deadlineAttempted || tick < b.deadline {
				continue
			}
			b.deadlineAttempted = true
			voices := voiceList(b.voices)
			if p.fallbackAvailable(b.fallback) {
				b.state = StateDraining
				b.plan = &migrationPlan{
					target: b.fallback,
					voices: voices,
					tick:   tick,
				}
				b.reason = ""
				events = append(events, DrainEvent{
					Kind:     EventMigrationPlanned,
					Bus:      b.name,
					Fallback: b.fallback,
					Tick:     tick,
					Bindings: len(voices),
					Voices:   cloneStrings(voices),
				})
				continue
			}

			reason := p.fallbackUnavailableReason(b.fallback)
			b.reason = reason
			p.blocked++
			events = append(events, DrainEvent{
				Kind:     EventMigrationBlocked,
				Bus:      b.name,
				Fallback: b.fallback,
				Tick:     tick,
				Bindings: len(voices),
				Voices:   cloneStrings(voices),
				Reason:   reason,
			})
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: %s", ErrFallbackUnavailable, reason)
			}

		case StateDraining:
			plan := b.plan
			if plan != nil && p.fallbackAvailable(plan.target) {
				target := p.buses[plan.target]
				for _, voice := range plan.voices {
					target.voices[voice] = struct{}{}
				}
				b.voices = map[string]struct{}{}
				b.state = StateReclaimed
				b.reason = ""
				b.deadlineAttempted = false
				moved := cloneStrings(plan.voices)
				b.plan = nil
				p.migrations++
				events = append(events,
					DrainEvent{
						Kind:     EventMigrated,
						Bus:      b.name,
						Fallback: plan.target,
						Tick:     tick,
						Bindings: len(moved),
						Voices:   moved,
					},
					DrainEvent{
						Kind: EventReclaimed,
						Bus:  b.name,
						Tick: tick,
					},
				)
				continue
			}

			target := b.fallback
			voices := voiceList(b.voices)
			if plan != nil {
				target = plan.target
				voices = cloneStrings(plan.voices)
			}
			reason := p.fallbackUnavailableReason(target)
			b.state = StateRetiring
			b.plan = nil
			b.reason = reason
			b.deadlineAttempted = true
			p.rollbacks++
			events = append(events, DrainEvent{
				Kind:     EventMigrationRolledBack,
				Bus:      b.name,
				Fallback: target,
				Tick:     tick,
				Bindings: len(voices),
				Voices:   cloneStrings(voices),
				Reason:   reason,
			})
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: %s", ErrFallbackUnavailable, reason)
			}
		}
	}
	return events, firstErr
}

// SetDeadline sets the drain window in logical frames. A zero or negative
// window reports ErrDeadlineInvalid. On an active bus the window is stored
// for the later removal without changing the state; on a retiring bus the
// deadline is recomputed from the frame the removal was accepted.
func (p *BusDrainPlanner) SetDeadline(name string, ticks int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if ticks <= 0 {
		return ErrDeadlineInvalid
	}
	b, ok := p.buses[name]
	if !ok || b.state == StateReclaimed {
		return ErrBusNotFound
	}
	if b.state == StateDraining {
		return ErrBusActive
	}

	b.window = ticks
	if b.state == StateRetiring {
		b.deadline = b.removeTick + ticks
		b.deadlineAttempted = false
		b.reason = ""
	}
	return nil
}

// Bind attaches one voice to a bus that is active or retiring. Voice
// identifiers are unique inside a bus, so a repeated bind is a no-op; a
// blank identifier is rejected as a whole.
func (p *BusDrainPlanner) Bind(name, voiceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	b, ok := p.buses[name]
	if !ok || b.state == StateReclaimed {
		return ErrBusNotFound
	}
	if b.state == StateDraining {
		return ErrBusActive
	}
	if strings.TrimSpace(voiceID) == "" {
		return ErrVoiceInvalid
	}

	b.voices[voiceID] = struct{}{}
	return nil
}

// Unbind detaches one voice. The voice must be bound to the bus; a voice
// that is not bound reports ErrVoiceNotFound, and so does any unbind against
// a bus that was already reclaimed.
func (p *BusDrainPlanner) Unbind(name, voiceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	b, ok := p.buses[name]
	if !ok {
		return ErrBusNotFound
	}
	if b.state == StateReclaimed {
		return ErrVoiceNotFound
	}
	if b.state == StateDraining {
		return ErrBusActive
	}
	if _, ok := b.voices[voiceID]; !ok {
		return ErrVoiceNotFound
	}
	delete(b.voices, voiceID)
	return nil
}

// State reports the lifecycle state of a bus. The state of a reclaimed bus
// stays readable.
func (p *BusDrainPlanner) State(name string) (DrainState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	b, ok := p.buses[name]
	if !ok {
		return "", ErrBusNotFound
	}
	return b.state, nil
}

// Bindings reports how many voices are attached to a bus.
func (p *BusDrainPlanner) Bindings(name string) int {
	p.mu.Lock()
	defer p.mu.Unlock()

	b, ok := p.buses[name]
	if !ok {
		return 0
	}
	return len(b.voices)
}

// Snapshot serializes the bus states, drain deadlines, binding lists and
// pending migration plans.
func (p *BusDrainPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	state := plannerSnapshot{
		Version:    snapshotVersion,
		Config:     p.cfg,
		Order:      cloneStrings(p.order),
		LastTick:   p.lastTick,
		HasTick:    p.hasTick,
		Migrations: p.migrations,
		Rollbacks:  p.rollbacks,
		Blocked:    p.blocked,
		Buses:      make([]busSnapshot, 0, len(p.order)),
	}
	for _, name := range p.order {
		b := p.buses[name]
		bs := busSnapshot{
			Name:              b.name,
			Fallback:          b.fallback,
			State:             b.state,
			Window:            b.window,
			RemoveTick:        b.removeTick,
			Deadline:          b.deadline,
			DeadlineAttempted: b.deadlineAttempted,
			Voices:            voiceList(b.voices),
			Reason:            b.reason,
		}
		if b.plan != nil {
			bs.Plan = &planSnapshot{
				Target: b.plan.target,
				Voices: cloneStrings(b.plan.voices),
				Tick:   b.plan.tick,
			}
		}
		state.Buses = append(state.Buses, bs)
	}
	return json.Marshal(state)
}

// Restore replaces the planner state with the snapshot content. Invalid
// snapshot data reports ErrInvalidSnapshot and leaves the current state
// untouched.
func (p *BusDrainPlanner) Restore(data []byte) error {
	var state plannerSnapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&state); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("%w: trailing snapshot data", ErrInvalidSnapshot)
	}

	restored, err := plannerFromSnapshot(state)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = restored.cfg
	p.order = restored.order
	p.buses = restored.buses
	p.lastTick = restored.lastTick
	p.hasTick = restored.hasTick
	p.migrations = restored.migrations
	p.rollbacks = restored.rollbacks
	p.blocked = restored.blocked
	return nil
}

// Stats summarizes buses and bindings by lifecycle state.
func (p *BusDrainPlanner) Stats() DrainStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := DrainStats{
		Buses:      len(p.buses),
		Migrations: p.migrations,
		Rollbacks:  p.rollbacks,
		Blocked:    p.blocked,
	}
	for _, b := range p.buses {
		stats.Bindings += len(b.voices)
		switch b.state {
		case StateActive:
			stats.Active++
		case StateRetiring:
			stats.Retiring++
		case StateDraining:
			stats.Draining++
		case StateReclaimed:
			stats.Reclaimed++
		}
	}
	return stats
}

const snapshotVersion = 1

type plannerSnapshot struct {
	Version    int           `json:"version"`
	Config     Config        `json:"config"`
	Order      []string      `json:"order"`
	LastTick   int           `json:"last_tick"`
	HasTick    bool          `json:"has_tick"`
	Migrations int           `json:"migrations"`
	Rollbacks  int           `json:"rollbacks"`
	Blocked    int           `json:"blocked"`
	Buses      []busSnapshot `json:"buses"`
}

type busSnapshot struct {
	Name              string        `json:"name"`
	Fallback          string        `json:"fallback"`
	State             DrainState    `json:"state"`
	Window            int           `json:"window"`
	RemoveTick        int           `json:"remove_tick"`
	Deadline          int           `json:"deadline"`
	DeadlineAttempted bool          `json:"deadline_attempted"`
	Voices            []string      `json:"voices"`
	Plan              *planSnapshot `json:"plan,omitempty"`
	Reason            string        `json:"reason,omitempty"`
}

type planSnapshot struct {
	Target string   `json:"target"`
	Voices []string `json:"voices"`
	Tick   int      `json:"tick"`
}

func plannerFromSnapshot(state plannerSnapshot) (*BusDrainPlanner, error) {
	if state.Version != snapshotVersion {
		return nil, fmt.Errorf("unsupported snapshot version %d", state.Version)
	}
	if state.Config.DrainWindow <= 0 {
		return nil, errors.New("invalid drain window")
	}
	if state.Migrations < 0 || state.Rollbacks < 0 || state.Blocked < 0 {
		return nil, errors.New("negative lifecycle counter")
	}
	if len(state.Order) != len(state.Buses) {
		return nil, errors.New("bus order does not match bus list")
	}

	records := make(map[string]busSnapshot, len(state.Buses))
	for _, bs := range state.Buses {
		if strings.TrimSpace(bs.Name) == "" {
			return nil, errors.New("blank bus name")
		}
		if _, ok := records[bs.Name]; ok {
			return nil, fmt.Errorf("duplicate bus %q", bs.Name)
		}
		records[bs.Name] = bs
	}
	for _, name := range state.Order {
		if _, ok := records[name]; !ok {
			return nil, fmt.Errorf("ordered bus %q is missing", name)
		}
	}
	seenOrder := make(map[string]bool, len(state.Order))
	for _, name := range state.Order {
		if seenOrder[name] {
			return nil, fmt.Errorf("duplicate ordered bus %q", name)
		}
		seenOrder[name] = true
	}

	restored := &BusDrainPlanner{
		cfg:        state.Config,
		order:      cloneStrings(state.Order),
		buses:      make(map[string]*bus, len(records)),
		lastTick:   state.LastTick,
		hasTick:    state.HasTick,
		migrations: state.Migrations,
		rollbacks:  state.Rollbacks,
		blocked:    state.Blocked,
	}
	for _, name := range state.Order {
		bs := records[name]
		if bs.Fallback != "" {
			if bs.Fallback == bs.Name {
				return nil, fmt.Errorf("bus %q is its own fallback", bs.Name)
			}
			if _, ok := records[bs.Fallback]; !ok {
				return nil, fmt.Errorf("bus %q has missing fallback %q", bs.Name, bs.Fallback)
			}
		}
		if bs.Window <= 0 {
			return nil, fmt.Errorf("bus %q has an invalid drain window", bs.Name)
		}
		if !validState(bs.State) {
			return nil, fmt.Errorf("bus %q has invalid state %q", bs.Name, bs.State)
		}
		if err := validateBusSnapshot(bs, state.LastTick, state.HasTick); err != nil {
			return nil, err
		}

		b := &bus{
			name:              bs.Name,
			fallback:          bs.Fallback,
			state:             bs.State,
			window:            bs.Window,
			removeTick:        bs.RemoveTick,
			deadline:          bs.Deadline,
			deadlineAttempted: bs.DeadlineAttempted,
			voices:            map[string]struct{}{},
			reason:            bs.Reason,
		}
		for _, voice := range bs.Voices {
			b.voices[voice] = struct{}{}
		}
		if bs.Plan != nil {
			b.plan = &migrationPlan{
				target: bs.Plan.Target,
				voices: cloneStrings(bs.Plan.Voices),
				tick:   bs.Plan.Tick,
			}
		}
		restored.buses[name] = b
	}
	return restored, nil
}

func validateBusSnapshot(bs busSnapshot, lastTick int, hasTick bool) error {
	if bs.State == StateRetiring && bs.Deadline != bs.RemoveTick+bs.Window {
		return fmt.Errorf("bus %q has an inconsistent drain deadline", bs.Name)
	}
	if bs.State == StateReclaimed && (len(bs.Voices) != 0 || bs.Plan != nil) {
		return fmt.Errorf("reclaimed bus %q still has voices or a migration plan", bs.Name)
	}
	if bs.State != StateDraining && bs.Plan != nil {
		return fmt.Errorf("bus %q has a migration plan while not draining", bs.Name)
	}
	if bs.State == StateDraining && bs.Plan == nil {
		return fmt.Errorf("draining bus %q has no migration plan", bs.Name)
	}
	if bs.State == StateActive && bs.DeadlineAttempted {
		return fmt.Errorf("active bus %q has an attempted deadline", bs.Name)
	}

	voiceSet, err := validateVoices(bs.Name, bs.Voices)
	if err != nil {
		return err
	}
	if bs.Plan == nil {
		return nil
	}

	if bs.State != StateDraining {
		return fmt.Errorf("bus %q has an unexpected migration plan", bs.Name)
	}
	if !hasTick || bs.Plan.Tick > lastTick {
		return fmt.Errorf("bus %q has a migration plan outside the processed frames", bs.Name)
	}
	if bs.Plan.Target == "" || bs.Plan.Target != bs.Fallback {
		return fmt.Errorf("bus %q has an invalid migration target", bs.Name)
	}
	planVoices, err := validateVoices(bs.Name, bs.Plan.Voices)
	if err != nil {
		return err
	}
	if len(voiceSet) == 0 || len(planVoices) != len(voiceSet) {
		return fmt.Errorf("bus %q has a migration plan that does not match its voices", bs.Name)
	}
	for voice := range voiceSet {
		if _, ok := planVoices[voice]; !ok {
			return fmt.Errorf("bus %q has a migration plan that does not match its voices", bs.Name)
		}
	}
	return nil
}

func validateVoices(busName string, voices []string) (map[string]struct{}, error) {
	set := make(map[string]struct{}, len(voices))
	for _, voice := range voices {
		if strings.TrimSpace(voice) == "" {
			return nil, fmt.Errorf("bus %q has a blank voice", busName)
		}
		if _, ok := set[voice]; ok {
			return nil, fmt.Errorf("bus %q has duplicate voice %q", busName, voice)
		}
		set[voice] = struct{}{}
	}
	return set, nil
}

func validState(state DrainState) bool {
	switch state {
	case StateActive, StateRetiring, StateDraining, StateReclaimed:
		return true
	default:
		return false
	}
}

func (p *BusDrainPlanner) reclaim(b *bus, tick int) DrainEvent {
	b.state = StateReclaimed
	b.voices = map[string]struct{}{}
	b.plan = nil
	b.reason = ""
	b.deadlineAttempted = false
	return DrainEvent{
		Kind: EventReclaimed,
		Bus:  b.name,
		Tick: tick,
	}
}

func (p *BusDrainPlanner) fallbackAvailable(name string) bool {
	if name == "" {
		return false
	}
	fb, ok := p.buses[name]
	return ok && fb.state == StateActive
}

func (p *BusDrainPlanner) fallbackUnavailableReason(name string) string {
	if name == "" {
		return "fallback bus is not configured"
	}
	fb, ok := p.buses[name]
	if !ok {
		return fmt.Sprintf("fallback bus %q is not registered", name)
	}
	return fmt.Sprintf("fallback bus %q is %s", name, fb.state)
}

func voiceList(voices map[string]struct{}) []string {
	out := make([]string, 0, len(voices))
	for voice := range voices {
		out = append(out, voice)
	}
	sort.Strings(out)
	return out
}

func cloneStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	return append([]string(nil), values...)
}
