package task

import (
	"encoding/json"
	"errors"
	"path"
	"strings"
	"sync"
)

// Error codes reported by a mount context.
var (
	// ErrContextNotFound reports an operation on a context that was never
	// opened or that has already been released.
	ErrContextNotFound = errors.New("mount context not found")
	// ErrBadPhase reports an operation that the current stage does not allow.
	ErrBadPhase = errors.New("operation is not allowed in the current mount phase")
	// ErrUnknownParam reports a parameter name that the context does not
	// recognise.
	ErrUnknownParam = errors.New("unknown mount parameter")
	// ErrDuplicateParam reports a parameter name that is already part of the
	// parameter set.
	ErrDuplicateParam = errors.New("duplicate mount parameter")
	// ErrReadOnlyFlag reports a read-only mount whose parameter set also holds
	// a writable-class parameter.
	ErrReadOnlyFlag = errors.New("read-only flag conflicts with a writable parameter")
	// ErrAttachFailed reports an attach target that is empty, outside the
	// allowed mount root or otherwise refused.
	ErrAttachFailed = errors.New("mount attach failed")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid mount context snapshot")
	// ErrInvalidParam reports an empty or over-long parameter name.
	ErrInvalidParam = errors.New("invalid mount parameter name")
	// ErrCreateFailed reports a create attempt whose source or file system
	// type is missing; the context is released by that failure.
	ErrCreateFailed = errors.New("mount create failed")
)

// MountState is the stage of one mount context. Stages only move forward:
// opened, params, created, attached or released.
type MountState string

const (
	// StateOpened is a context that was opened but holds no parameters yet.
	StateOpened MountState = "opened"
	// StateParams is a context whose parameter set is being assembled.
	StateParams MountState = "params"
	// StateCreated is a context whose parameters and flags are frozen.
	StateCreated MountState = "created"
	// StateAttached is a context that produced a mounted result.
	StateAttached MountState = "attached"
	// StateReleased is a context that was aborted or released by a failed
	// create; it no longer accepts any operation.
	StateReleased MountState = "released"
)

// Recognised string parameter keys. Key comparison is case sensitive.
const (
	KeyMode     = "mode"
	KeyUID      = "uid"
	KeyGID      = "gid"
	KeySize     = "size"
	KeyWritable = "rw"
)

// Recognised flag keys. A flag carries no value; it is either set or absent.
const (
	FlagReadOnly = "ro"
	FlagNoDev    = "nodev"
	FlagNoExec   = "noexec"
)

const (
	// MountRoot is the only target root a context may attach under.
	MountRoot = "/mnt"
	// maxParamKeyLen is the longest accepted parameter name.
	maxParamKeyLen = 64
)

// Param is one accepted parameter or flag. Flag marks a flag entry, which
// carries no value; Frozen marks a parameter that was fixed by create.
type Param struct {
	Key    string
	Value  string
	Flag   bool
	Frozen bool
}

// MountResult is the fixed mount produced by create and completed by attach.
// Stage is the stage the result belongs to, so one read always reports a whole
// result.
type MountResult struct {
	Stage    MountState
	Source   string
	FSType   string
	Target   string
	ReadOnly bool
	NoDev    bool
	NoExec   bool
	Params   []Param
}

// AuditEvent is one refused mount attempt. Seq grows by one per event and
// earlier events never change.
type AuditEvent struct {
	Seq    int
	Action string
	Target string
	Reason string
}

// MountStats summarizes the operations of one context. Rejects is the sum of
// the three rejection kinds.
type MountStats struct {
	Opens                 int
	Creates               int
	Attaches              int
	Aborts                int
	Rejects               int
	PhaseRejects          int
	UnknownParamRejects   int
	DuplicateParamRejects int
	AuditEvents           int
}

// MountContextParams assembles the parameters and flags of one file system
// mount, freezes them at create time and tracks the attach stage.
type MountContextParams struct {
	mu     sync.RWMutex
	opened bool
	stage  MountState

	source string
	fstype string

	params []Param
	index  map[string]int
	flags  map[string]bool
	frozen bool
	result *MountResult
	audit  []AuditEvent
	stats  MountStats
}

// knownStringParams is the closed set of accepted string keys.
var knownStringParams = map[string]bool{
	KeyMode:     true,
	KeyUID:      true,
	KeyGID:      true,
	KeySize:     true,
	KeyWritable: true,
}

// knownFlags is the closed set of accepted flag keys.
var knownFlags = map[string]bool{
	FlagReadOnly: true,
	FlagNoDev:    true,
	FlagNoExec:   true,
}

// NewMountContextParams creates an empty, unopened mount context.
func NewMountContextParams() *MountContextParams {
	return &MountContextParams{}
}

// Open records the source and file system type and moves the context to the
// opened stage.
func (m *MountContextParams) Open(source, fstype string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	switch {
	case m.stage == StateReleased:
		m.stats.PhaseRejects++
		return ErrContextNotFound
	case m.opened:
		m.stats.PhaseRejects++
		return ErrBadPhase
	}

	m.opened = true
	m.stage = StateOpened
	m.source = source
	m.fstype = fstype
	m.index = make(map[string]int)
	m.flags = make(map[string]bool)
	m.stats.Opens++
	return nil
}

// SetString adds one string parameter during the parameter stage.
func (m *MountContextParams) SetString(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.setParamLocked(key, value, false)
}

// SetFlag adds one flag during the parameter stage.
func (m *MountContextParams) SetFlag(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.setParamLocked(key, "", true)
}

// Create freezes the parameter set and the three mount flags.
func (m *MountContextParams) Create() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.stage == StateReleased {
		m.stats.PhaseRejects++
		return ErrContextNotFound
	}
	if m.stage == StateCreated || m.stage == StateAttached {
		m.stats.PhaseRejects++
		return ErrBadPhase
	}

	// A failed create releases the whole context atomically: no half-mounted
	// state survives and every later operation reports a missing context.
	if m.source == "" || m.fstype == "" {
		m.releaseLocked()
		return ErrCreateFailed
	}

	// Read-only and writable-class parameters cannot be frozen together. The
	// context stays in the parameter stage and nothing is created.
	if m.flags[FlagReadOnly] && m.hasParamLocked(KeyWritable) {
		return ErrReadOnlyFlag
	}

	frozenParams := cloneParams(m.params)
	for i := range frozenParams {
		frozenParams[i].Frozen = true
	}

	result := &MountResult{
		Stage:    StateCreated,
		Source:   m.source,
		FSType:   m.fstype,
		ReadOnly: m.flags[FlagReadOnly],
		NoDev:    m.flags[FlagNoDev],
		NoExec:   m.flags[FlagNoExec],
		Params:   frozenParams,
	}

	// Stage advancement and parameter freezing happen in one critical
	// section, so a reader can never observe a half-updated context.
	for i := range m.params {
		m.params[i].Frozen = true
	}
	m.frozen = true
	m.result = result
	m.stage = StateCreated
	m.stats.Creates++
	return nil
}

// Attach mounts the created context on the given target.
func (m *MountContextParams) Attach(target string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.stage == StateReleased {
		m.stats.PhaseRejects++
		return ErrContextNotFound
	}
	// Repeated attach on an already mounted context is idempotent and keeps
	// returning the original conclusion.
	if m.stage == StateAttached {
		return nil
	}
	if m.stage != StateCreated {
		m.stats.PhaseRejects++
		return ErrBadPhase
	}

	// An empty target is a plain attach failure without an audit event.
	if target == "" {
		return ErrAttachFailed
	}

	// Only targets under the mount root are authorized. The raw target is
	// recorded while the cleaned form is used for the permission check.
	cleaned := path.Clean(target)
	if cleaned != MountRoot && !strings.HasPrefix(cleaned, MountRoot+"/") {
		event := AuditEvent{
			Seq:    len(m.audit) + 1,
			Action: "attach",
			Target: target,
			Reason: "permission",
		}
		m.audit = append(m.audit, event)
		m.stats.AuditEvents++
		return ErrAttachFailed
	}

	m.result.Stage = StateAttached
	m.result.Target = target
	m.stage = StateAttached
	m.stats.Attaches++
	return nil
}

// Params returns the accepted parameter set in insertion order.
func (m *MountContextParams) Params() []Param {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.stage == StateReleased {
		return nil
	}
	return cloneParams(m.params)
}

// State reports the current stage of the context.
func (m *MountContextParams) State() (MountState, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.opened {
		return MountState(""), false
	}
	return m.stage, true
}

// Abort releases the context without producing a mount.
func (m *MountContextParams) Abort() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.stage == StateReleased {
		m.stats.PhaseRejects++
		return ErrContextNotFound
	}
	if m.stage == StateAttached {
		m.stats.PhaseRejects++
		return ErrBadPhase
	}

	m.stats.Aborts++
	m.releaseLocked()
	return nil
}

// Snapshot serializes the stage, the parameter set and the frozen flags.
func (m *MountContextParams) Snapshot() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	snap := mountSnapshot{
		Opened: m.opened,
		Stage:  string(m.stage),
		Source: m.source,
		FSType: m.fstype,
		Params: cloneParams(m.params),
		Flags:  cloneFlags(m.flags),
		Frozen: m.frozen,
		Stats:  m.snapshotStatsLocked(),
	}
	if m.result != nil {
		result := *m.result
		result.Params = cloneParams(m.result.Params)
		snap.Result = &result
	}
	snap.Audit = append([]AuditEvent(nil), m.audit...)

	data, err := json.Marshal(&snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole context with the snapshot content.
func (m *MountContextParams) Restore(data []byte) error {
	var snap mountSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}

	stage := MountState(snap.Stage)
	switch stage {
	case StateOpened, StateParams, StateCreated, StateAttached, StateReleased:
	default:
		return ErrInvalidSnapshot
	}
	if !snap.Opened && stage != StateReleased {
		return ErrInvalidSnapshot
	}
	if (stage == StateCreated || stage == StateAttached) && snap.Result == nil {
		return ErrInvalidSnapshot
	}
	if stage == StateAttached && (snap.Result == nil || snap.Result.Target == "") {
		return ErrInvalidSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.opened = snap.Opened
	m.stage = stage
	m.source = snap.Source
	m.fstype = snap.FSType
	m.params = cloneParams(snap.Params)
	m.index = make(map[string]int, len(m.params))
	for i, p := range m.params {
		m.index[p.Key] = i
	}
	m.flags = cloneFlags(snap.Flags)
	m.frozen = snap.Frozen
	m.stats = snap.Stats
	m.audit = append([]AuditEvent(nil), snap.Audit...)
	if snap.Result != nil {
		result := *snap.Result
		result.Params = cloneParams(snap.Result.Params)
		m.result = &result
	} else {
		m.result = nil
	}
	return nil
}

// Stats summarizes opens, creates, attaches, aborts and rejections.
func (m *MountContextParams) Stats() MountStats {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshotStatsLocked()
}

// Result reports the mount result once create or attach produced one.
func (m *MountContextParams) Result() (MountResult, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.result == nil || m.stage == StateReleased {
		return MountResult{}, false
	}
	result := *m.result
	result.Params = cloneParams(m.result.Params)
	return result, true
}

// Audit returns the refused mount attempts in append order.
func (m *MountContextParams) Audit() []AuditEvent {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]AuditEvent(nil), m.audit...)
}

// mountSnapshot is the serialized form of a whole context, including the
// frozen flags and the fixed mount result.
type mountSnapshot struct {
	Opened bool            `json:"opened"`
	Stage  string          `json:"stage"`
	Source string          `json:"source"`
	FSType string          `json:"fstype"`
	Params []Param         `json:"params"`
	Flags  map[string]bool `json:"flags"`
	Frozen bool            `json:"frozen"`
	Result *MountResult    `json:"result,omitempty"`
	Audit  []AuditEvent    `json:"audit"`
	Stats  MountStats      `json:"stats"`
}

// setParamLocked validates and stores one string parameter or flag. All
// rejection accounting happens here while the write lock is held.
func (m *MountContextParams) setParamLocked(key, value string, isFlag bool) error {
	if m.stage == StateReleased {
		m.stats.PhaseRejects++
		return ErrContextNotFound
	}
	if !m.opened || m.stage == StateCreated || m.stage == StateAttached {
		m.stats.PhaseRejects++
		return ErrBadPhase
	}

	if key == "" || len(key) > maxParamKeyLen {
		return ErrInvalidParam
	}

	if isFlag {
		if !knownFlags[key] {
			m.stats.UnknownParamRejects++
			return ErrUnknownParam
		}
	} else if !knownStringParams[key] {
		m.stats.UnknownParamRejects++
		return ErrUnknownParam
	}

	if _, exists := m.index[key]; exists {
		m.stats.DuplicateParamRejects++
		return ErrDuplicateParam
	}

	m.params = append(m.params, Param{Key: key, Value: value, Flag: isFlag})
	m.index[key] = len(m.params) - 1
	if isFlag {
		m.flags[key] = true
	}
	m.stage = StateParams
	return nil
}

// hasParamLocked reports whether the parameter set already holds a key.
func (m *MountContextParams) hasParamLocked(key string) bool {
	_, exists := m.index[key]
	return exists
}

// snapshotStatsLocked returns the counters with Rejects derived from the
// three separate rejection kinds, so the total can never drift out of sync.
func (m *MountContextParams) snapshotStatsLocked() MountStats {
	stats := m.stats
	stats.Rejects = stats.PhaseRejects + stats.UnknownParamRejects + stats.DuplicateParamRejects
	return stats
}

// releaseLocked drops every mount artefact but keeps the cumulative counters
// and audit trail; the context becomes unusable afterwards.
func (m *MountContextParams) releaseLocked() {
	m.stage = StateReleased
	m.params = nil
	m.index = nil
	m.flags = nil
	m.frozen = false
	m.result = nil
	m.source = ""
	m.fstype = ""
}

// cloneParams returns an independent copy of a parameter slice.
func cloneParams(params []Param) []Param {
	if params == nil {
		return nil
	}
	cloned := make([]Param, len(params))
	copy(cloned, params)
	return cloned
}

// cloneFlags returns an independent copy of the flag set.
func cloneFlags(flags map[string]bool) map[string]bool {
	if flags == nil {
		return nil
	}
	cloned := make(map[string]bool, len(flags))
	for key, value := range flags {
		cloned[key] = value
	}
	return cloned
}
