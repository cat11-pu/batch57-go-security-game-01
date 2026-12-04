package task

import (
	"errors"
	"path"
	"sort"
	"strings"
	"sync"
)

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
	if maxStages < 0 {
		maxStages = 0
	}
	return &MultistageCopyOrigin{
		maxStages: maxStages,
		stages:    make(map[string]*stageRecord),
	}
}

// normalizePath cleans a file path so equivalent spellings compare equal.
func normalizePath(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", ErrInvalidPath
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == "/" || strings.HasPrefix(cleaned, "../") {
		return "", ErrInvalidPath
	}
	return cleaned, nil
}

// AddStage registers a stage identifier. Repeated identifiers are idempotent.
func (o *MultistageCopyOrigin) AddStage(id string) error {
	if strings.TrimSpace(id) == "" {
		return ErrInvalidStage
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.stages[id]; ok {
		return nil
	}
	if len(o.order) >= o.maxStages {
		return ErrTooManyStages
	}
	o.stages[id] = &stageRecord{files: make(map[string]*fileRecord)}
	o.order = append(o.order, id)
	return nil
}

// AddFile records a locally introduced file in a stage.
func (o *MultistageCopyOrigin) AddFile(stageID, path, pkg string) error {
	cleaned, err := normalizePath(path)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	stage, ok := o.stages[stageID]
	if !ok {
		return ErrStageNotFound
	}
	if _, exists := stage.files[cleaned]; exists {
		o.appendAuditLocked(AuditEvent{
			Kind:  AuditOverwrite,
			Stage: stageID,
			Path:  cleaned,
			Pkg:   pkg,
		})
	}
	stage.files[cleaned] = &fileRecord{pkg: pkg, local: true}
	return nil
}

// CopyFile copies one path from a source stage into a target stage and keeps
// the source edge.
func (o *MultistageCopyOrigin) CopyFile(fromStage, toStage, path string) error {
	if fromStage == toStage {
		return ErrCopySelf
	}
	cleaned, err := normalizePath(path)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	src, ok := o.stages[fromStage]
	if !ok {
		return ErrStageNotFound
	}
	dst, ok := o.stages[toStage]
	if !ok {
		return ErrStageNotFound
	}
	srcFile, ok := src.files[cleaned]
	if !ok {
		return ErrSourcePathMissing
	}
	dst.files[cleaned] = &fileRecord{
		pkg:       srcFile.pkg,
		fromStage: fromStage,
		fromPath:  cleaned,
		local:     false,
	}
	o.appendAuditLocked(AuditEvent{
		Kind:      AuditCopy,
		Stage:     toStage,
		FromStage: fromStage,
		Path:      cleaned,
		Pkg:       srcFile.pkg,
	})
	return nil
}

// appendAuditLocked appends one event; the caller must hold the write lock.
func (o *MultistageCopyOrigin) appendAuditLocked(ev AuditEvent) {
	ev.Seq = len(o.audits) + 1
	o.audits = append(o.audits, ev)
}

// originLocked resolves the attribution of one file; caller holds any lock.
func (o *MultistageCopyOrigin) originLocked(stageID, cleaned string) (OriginEdge, error) {
	stage, ok := o.stages[stageID]
	if !ok {
		return OriginEdge{}, ErrStageNotFound
	}
	rec, ok := stage.files[cleaned]
	if !ok {
		return OriginEdge{}, ErrPackageNotFound
	}
	if rec.local {
		return OriginEdge{
			Stage: stageID,
			Path:  cleaned,
			Local: true,
			Chain: []OriginStep{{Stage: stageID, Path: cleaned}},
		}, nil
	}
	edge := OriginEdge{Stage: rec.fromStage, Path: rec.fromPath}
	visited := map[string]bool{stageID + "\x00" + cleaned: true}
	cur := rec
	for {
		edge.Chain = append(edge.Chain, OriginStep{Stage: cur.fromStage, Path: cur.fromPath})
		key := cur.fromStage + "\x00" + cur.fromPath
		if visited[key] {
			return OriginEdge{}, ErrAmbiguousOrigin
		}
		visited[key] = true
		nextStage, ok := o.stages[cur.fromStage]
		if !ok {
			return OriginEdge{}, ErrStageNotFound
		}
		next, ok := nextStage.files[cur.fromPath]
		if !ok {
			return OriginEdge{}, ErrAmbiguousOrigin
		}
		if next.local {
			return edge, nil
		}
		cur = next
	}
}

// Origin reports the attribution of one file in one stage.
func (o *MultistageCopyOrigin) Origin(stageID, path string) (OriginEdge, error) {
	cleaned, err := normalizePath(path)
	if err != nil {
		return OriginEdge{}, err
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.originLocked(stageID, cleaned)
}

// Packages lists the packages reachable in one stage in ascending order.
func (o *MultistageCopyOrigin) Packages(stageID string) ([]string, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	stage, ok := o.stages[stageID]
	if !ok {
		return nil, ErrStageNotFound
	}
	seen := make(map[string]bool, len(stage.files))
	pkgs := make([]string, 0, len(stage.files))
	for _, rec := range stage.files {
		if !seen[rec.pkg] {
			seen[rec.pkg] = true
			pkgs = append(pkgs, rec.pkg)
		}
	}
	sort.Strings(pkgs)
	return pkgs, nil
}

// Unreachable lists packages of earlier stages that the queried stage did not
// receive.
func (o *MultistageCopyOrigin) Unreachable(stageID string) ([]string, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	stage, ok := o.stages[stageID]
	if !ok {
		return nil, ErrStageNotFound
	}
	reached := make(map[string]bool, len(stage.files))
	for _, rec := range stage.files {
		reached[rec.pkg] = true
	}
	seen := make(map[string]bool)
	var missing []string
	for _, id := range o.order {
		if id == stageID {
			break
		}
		for _, rec := range o.stages[id].files {
			if !reached[rec.pkg] && !seen[rec.pkg] {
				seen[rec.pkg] = true
				missing = append(missing, rec.pkg)
			}
		}
	}
	sort.Strings(missing)
	return missing, nil
}

// Stages returns stage identifiers in registration order.
func (o *MultistageCopyOrigin) Stages() []string {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return append([]string(nil), o.order...)
}

// ListLayers returns the stages that currently hold at least one file.
func (o *MultistageCopyOrigin) ListLayers() []string {
	o.mu.RLock()
	defer o.mu.RUnlock()
	var layers []string
	for _, id := range o.order {
		if len(o.stages[id].files) > 0 {
			layers = append(layers, id)
		}
	}
	return layers
}

// Validate checks the stage budget, source edges and local markers.
func (o *MultistageCopyOrigin) Validate() error {
	o.mu.RLock()
	defer o.mu.RUnlock()
	if len(o.order) > o.maxStages {
		return ErrTooManyStages
	}
	for _, id := range o.order {
		for cleaned, rec := range o.stages[id].files {
			if rec.local {
				continue
			}
			if _, ok := o.stages[rec.fromStage]; !ok {
				return ErrStageNotFound
			}
			if _, err := o.originLocked(id, cleaned); err != nil {
				return err
			}
		}
	}
	return nil
}

// AuditEvents returns the append-only audit trail in occurrence order.
func (o *MultistageCopyOrigin) AuditEvents() []AuditEvent {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return append([]AuditEvent(nil), o.audits...)
}

// Snapshot captures stages, files, source edges and audit events.
func (o *MultistageCopyOrigin) Snapshot() (Snapshot, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	snap := Snapshot{
		Stages: append([]string(nil), o.order...),
		Audits: append([]AuditEvent(nil), o.audits...),
	}
	for _, id := range o.order {
		stage := o.stages[id]
		paths := make([]string, 0, len(stage.files))
		for p := range stage.files {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			rec := stage.files[p]
			snap.Files = append(snap.Files, FileRecord{
				StageID:   id,
				Path:      p,
				Pkg:       rec.pkg,
				FromStage: rec.fromStage,
				FromPath:  rec.fromPath,
				Local:     rec.local,
			})
		}
	}
	return snap, nil
}

// Restore replaces the state with snapshot content after consistency checks.
func (o *MultistageCopyOrigin) Restore(s Snapshot) error {
	order := make([]string, 0, len(s.Stages))
	stages := make(map[string]*stageRecord, len(s.Stages))
	for _, id := range s.Stages {
		if strings.TrimSpace(id) == "" {
			return ErrInvalidSnapshot
		}
		if _, dup := stages[id]; dup {
			return ErrInvalidSnapshot
		}
		stages[id] = &stageRecord{files: make(map[string]*fileRecord)}
		order = append(order, id)
	}
	if len(order) > o.maxStages {
		return ErrInvalidSnapshot
	}
	for _, f := range s.Files {
		stage, ok := stages[f.StageID]
		if !ok {
			return ErrInvalidSnapshot
		}
		cleaned, err := normalizePath(f.Path)
		if err != nil {
			return ErrInvalidSnapshot
		}
		rec := &fileRecord{pkg: f.Pkg, local: f.Local}
		if !f.Local {
			if _, ok := stages[f.FromStage]; !ok {
				return ErrInvalidSnapshot
			}
			fromPath, err := normalizePath(f.FromPath)
			if err != nil {
				return ErrInvalidSnapshot
			}
			rec.fromStage = f.FromStage
			rec.fromPath = fromPath
		}
		stage.files[cleaned] = rec
	}
	// Every source edge must resolve to a local introduction without cycles.
	for _, id := range order {
		for p, rec := range stages[id].files {
			if rec.local {
				continue
			}
			visited := map[string]bool{id + "\x00" + p: true}
			cur := rec
			for {
				key := cur.fromStage + "\x00" + cur.fromPath
				if visited[key] {
					return ErrInvalidSnapshot
				}
				visited[key] = true
				nextStage, ok := stages[cur.fromStage]
				if !ok {
					return ErrInvalidSnapshot
				}
				next, ok := nextStage.files[cur.fromPath]
				if !ok {
					return ErrInvalidSnapshot
				}
				if next.local {
					break
				}
				cur = next
			}
		}
	}
	audits := append([]AuditEvent(nil), s.Audits...)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.order = order
	o.stages = stages
	o.audits = audits
	return nil
}

// Stats summarizes stages, files and audit events.
func (o *MultistageCopyOrigin) Stats() Stats {
	o.mu.RLock()
	defer o.mu.RUnlock()
	stats := Stats{Stages: len(o.order), Audits: len(o.audits)}
	for _, id := range o.order {
		for _, rec := range o.stages[id].files {
			stats.Files++
			if rec.local {
				stats.Local++
			} else {
				stats.Copied++
			}
		}
	}
	return stats
}
