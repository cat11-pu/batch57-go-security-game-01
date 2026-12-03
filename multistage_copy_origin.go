package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidStage reports a blank stage identifier.
	ErrInvalidStage = errors.New("invalid stage")
	// ErrTooManyStages reports that the stage budget is exhausted.
	ErrTooManyStages = errors.New("too many stages")
	// ErrStageNotFound reports an unknown stage identifier.
	ErrStageNotFound = errors.New("stage not found")
	// ErrInvalidPath reports a path that cannot be normalized.
	ErrInvalidPath = errors.New("invalid path")
	// ErrSourcePathMissing reports that the source stage has no such path.
	ErrSourcePathMissing = errors.New("source path missing")
	// ErrCopySelf reports a copy from a stage into itself.
	ErrCopySelf = errors.New("copy to the same stage")
	// ErrPackageNotFound reports that the stage has no file at the path.
	ErrPackageNotFound = errors.New("package not found")
	// ErrAmbiguousOrigin reports a source edge that cannot be followed to a
	// single local introduction.
	ErrAmbiguousOrigin = errors.New("ambiguous origin")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// Audit event kinds. Every cross-stage copy and every local overwrite appends
// exactly one event.
const (
	AuditCopy      = "copy"
	AuditOverwrite = "overwrite"
)

// OriginStep is one hop of a source chain, ordered from the queried stage
// towards the stage that introduced the file locally.
type OriginStep struct {
	Stage string
	Path  string
}

// OriginEdge is the attribution of one file. Local files carry the local
// marker; copied files carry the direct source stage and path plus the full
// source chain ordered from near to far.
type OriginEdge struct {
	Stage string
	Path  string
	Local bool
	Chain []OriginStep
}

// AuditEvent records one append-only state change.
type AuditEvent struct {
	Seq       int
	Kind      string
	Stage     string
	FromStage string
	Path      string
	Pkg       string
}

// FileRecord is one file entry inside a snapshot.
type FileRecord struct {
	StageID   string
	Path      string
	Pkg       string
	FromStage string
	FromPath  string
	Local     bool
}

// Snapshot holds stages, file entries, source edges and audit events.
type Snapshot struct {
	Stages []string
	Files  []FileRecord
	Audits []AuditEvent
}

// Stats summarizes one origin tracker.
type Stats struct {
	Stages int
	Files  int
	Copied int
	Local  int
	Audits int
}

type stageRecord struct {
	files map[string]*fileRecord
}

type fileRecord struct {
	pkg       string
	fromStage string
	fromPath  string
	local     bool
}

// MultistageCopyOrigin tracks stages, files and cross-stage source edges, and
// attributes packages back to the stage that introduced them.
type MultistageCopyOrigin struct {
	mu        sync.RWMutex
	maxStages int
	order     []string
	stages    map[string]*stageRecord
	audits    []AuditEvent
}

// NewMultistageCopyOrigin creates an empty origin tracker with a stage budget.
func NewMultistageCopyOrigin(maxStages int) *MultistageCopyOrigin {
	return &MultistageCopyOrigin{maxStages: maxStages}
}

// AddStage registers a stage identifier. Repeated identifiers are idempotent.
func (o *MultistageCopyOrigin) AddStage(id string) error {
	return errNotImplemented
}

// AddFile records a locally introduced file in a stage.
func (o *MultistageCopyOrigin) AddFile(stageID, path, pkg string) error {
	return errNotImplemented
}

// CopyFile copies one path from a source stage into a target stage and keeps
// the source edge.
func (o *MultistageCopyOrigin) CopyFile(fromStage, toStage, path string) error {
	return errNotImplemented
}

// Origin reports the attribution of one file in one stage.
func (o *MultistageCopyOrigin) Origin(stageID, path string) (OriginEdge, error) {
	return OriginEdge{}, errNotImplemented
}

// Packages lists the packages reachable in one stage in ascending order.
func (o *MultistageCopyOrigin) Packages(stageID string) ([]string, error) {
	return nil, errNotImplemented
}

// Unreachable lists packages of earlier stages that the queried stage did not
// receive.
func (o *MultistageCopyOrigin) Unreachable(stageID string) ([]string, error) {
	return nil, errNotImplemented
}

// Stages returns stage identifiers in registration order.
func (o *MultistageCopyOrigin) Stages() []string {
	return nil
}

// ListLayers returns the stages that currently hold at least one file.
func (o *MultistageCopyOrigin) ListLayers() []string {
	return nil
}

// Validate checks the stage budget, source edges and local markers.
func (o *MultistageCopyOrigin) Validate() error {
	return errNotImplemented
}

// AuditEvents returns the append-only audit trail in occurrence order.
func (o *MultistageCopyOrigin) AuditEvents() []AuditEvent {
	return nil
}

// Snapshot captures stages, files, source edges and audit events.
func (o *MultistageCopyOrigin) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the state with snapshot content after consistency checks.
func (o *MultistageCopyOrigin) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes stages, files and audit events.
func (o *MultistageCopyOrigin) Stats() Stats {
	return Stats{}
}
