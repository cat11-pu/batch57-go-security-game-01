package task

import "errors"

// errNotImplemented is returned by every entry point while the mount context
// behaviour is still missing.
var errNotImplemented = errors.New("not implemented")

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
type MountContextParams struct{}

// NewMountContextParams creates an empty, unopened mount context.
func NewMountContextParams() *MountContextParams {
	return &MountContextParams{}
}

// Open records the source and file system type and moves the context to the
// opened stage.
func (m *MountContextParams) Open(source, fstype string) error {
	return errNotImplemented
}

// SetString adds one string parameter during the parameter stage.
func (m *MountContextParams) SetString(key, value string) error {
	return errNotImplemented
}

// SetFlag adds one flag during the parameter stage.
func (m *MountContextParams) SetFlag(key string) error {
	return errNotImplemented
}

// Create freezes the parameter set and the three mount flags.
func (m *MountContextParams) Create() error {
	return errNotImplemented
}

// Attach mounts the created context on the given target.
func (m *MountContextParams) Attach(target string) error {
	return errNotImplemented
}

// Params returns the accepted parameter set in insertion order.
func (m *MountContextParams) Params() []Param {
	return nil
}

// State reports the current stage of the context.
func (m *MountContextParams) State() (MountState, bool) {
	return MountState(""), false
}

// Abort releases the context without producing a mount.
func (m *MountContextParams) Abort() error {
	return errNotImplemented
}

// Snapshot serializes the stage, the parameter set and the frozen flags.
func (m *MountContextParams) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole context with the snapshot content.
func (m *MountContextParams) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes opens, creates, attaches, aborts and rejections.
func (m *MountContextParams) Stats() MountStats {
	return MountStats{}
}

// Result reports the mount result once create or attach produced one.
func (m *MountContextParams) Result() (MountResult, bool) {
	return MountResult{}, false
}

// Audit returns the refused mount attempts in append order.
func (m *MountContextParams) Audit() []AuditEvent {
	return nil
}
