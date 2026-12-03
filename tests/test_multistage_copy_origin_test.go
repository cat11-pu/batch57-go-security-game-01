package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-13"
)

func newOrigin(t *testing.T, maxStages int) *impl.MultistageCopyOrigin {
	t.Helper()
	o := impl.NewMultistageCopyOrigin(maxStages)
	if o == nil {
		t.Fatal("NewMultistageCopyOrigin returned nil")
	}
	return o
}

func mustStage(t *testing.T, o *impl.MultistageCopyOrigin, id string) {
	t.Helper()
	if err := o.AddStage(id); err != nil {
		t.Fatalf("AddStage(%q) failed: %v", id, err)
	}
}

func mustFile(t *testing.T, o *impl.MultistageCopyOrigin, stageID, path, pkg string) {
	t.Helper()
	if err := o.AddFile(stageID, path, pkg); err != nil {
		t.Fatalf("AddFile(%q, %q, %q) failed: %v", stageID, path, pkg, err)
	}
}

func mustCopy(t *testing.T, o *impl.MultistageCopyOrigin, fromStage, toStage, path string) {
	t.Helper()
	if err := o.CopyFile(fromStage, toStage, path); err != nil {
		t.Fatalf("CopyFile(%q, %q, %q) failed: %v", fromStage, toStage, path, err)
	}
}

func mustOrigin(t *testing.T, o *impl.MultistageCopyOrigin, stageID, path string) impl.OriginEdge {
	t.Helper()
	edge, err := o.Origin(stageID, path)
	if err != nil {
		t.Fatalf("Origin(%q, %q) failed: %v", stageID, path, err)
	}
	return edge
}

func mustPackages(t *testing.T, o *impl.MultistageCopyOrigin, stageID string) []string {
	t.Helper()
	pkgs, err := o.Packages(stageID)
	if err != nil {
		t.Fatalf("Packages(%q) failed: %v", stageID, err)
	}
	return pkgs
}

func TestAddStageUniqueIdempotentAndLimit(t *testing.T) {
	o := newOrigin(t, 2)
	mustStage(t, o, "build")
	mustStage(t, o, "build")
	mustStage(t, o, "final")

	if err := o.AddStage("extra"); !errors.Is(err, impl.ErrTooManyStages) {
		t.Fatalf("AddStage past the budget error = %v, want ErrTooManyStages", err)
	}
	if got := strings.Join(o.Stages(), ","); got != "build,final" {
		t.Fatalf("Stages after the rejected stage = %q, want build,final", got)
	}
	if stats := o.Stats(); stats.Stages != 2 {
		t.Fatalf("Stats.Stages = %d, want 2", stats.Stages)
	}

	if err := o.AddStage(""); !errors.Is(err, impl.ErrInvalidStage) {
		t.Fatalf("AddStage with a blank identifier error = %v, want ErrInvalidStage", err)
	}
}

func TestAddFileRequiresStageAndNormalizesPath(t *testing.T) {
	o := newOrigin(t, 3)
	if err := o.AddFile("ghost", "app/core/lib.so", "pkg-a"); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("AddFile on an unknown stage error = %v, want ErrStageNotFound", err)
	}
	mustStage(t, o, "build")
	mustFile(t, o, "build", "app/./core//lib.so", "pkg-a")

	edge := mustOrigin(t, o, "build", "app/core/lib.so")
	if !edge.Local {
		t.Fatalf("local file edge = %+v, want the local marker", edge)
	}
	if edge.Stage != "build" || edge.Path != "app/core/lib.so" {
		t.Fatalf("local edge = %+v, want build/app/core/lib.so", edge)
	}
	if len(edge.Chain) != 1 || edge.Chain[0].Stage != "build" || edge.Chain[0].Path != "app/core/lib.so" {
		t.Fatalf("local chain = %+v, want one step at build/app/core/lib.so", edge.Chain)
	}

	if err := o.AddFile("build", "", "pkg-a"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("AddFile with a blank path error = %v, want ErrInvalidPath", err)
	}
}

func TestAddFileRepeatedRegistrationLastWins(t *testing.T) {
	o := newOrigin(t, 3)
	mustStage(t, o, "build")
	mustFile(t, o, "build", "app/core/lib.so", "pkg-old")
	mustFile(t, o, "build", "app/core/lib.so", "pkg-new")

	if got := strings.Join(mustPackages(t, o, "build"), ","); got != "pkg-new" {
		t.Fatalf("Packages after repeated registration = %q, want pkg-new", got)
	}
	edge := mustOrigin(t, o, "build", "app/core/lib.so")
	if !edge.Local || edge.Stage != "build" {
		t.Fatalf("edge after repeated registration = %+v, want a local build file", edge)
	}
	if stats := o.Stats(); stats.Files != 1 || stats.Local != 1 {
		t.Fatalf("Stats after repeated registration = %+v, want one local file", stats)
	}
}

func TestCopyFileRejectsSelfMissingStageAndMissingSource(t *testing.T) {
	o := newOrigin(t, 4)
	mustStage(t, o, "build")
	mustStage(t, o, "final")
	mustFile(t, o, "build", "app/core/lib.so", "pkg-a")

	if err := o.CopyFile("build", "build", "app/core/lib.so"); !errors.Is(err, impl.ErrCopySelf) {
		t.Fatalf("copy onto the same stage error = %v, want ErrCopySelf", err)
	}
	if err := o.CopyFile("build", "ghost", "app/core/lib.so"); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("copy into an unknown stage error = %v, want ErrStageNotFound", err)
	}
	if err := o.CopyFile("ghost", "final", "app/core/lib.so"); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("copy from an unknown stage error = %v, want ErrStageNotFound", err)
	}
	if err := o.CopyFile("build", "final", "app/other/lib.so"); !errors.Is(err, impl.ErrSourcePathMissing) {
		t.Fatalf("copy of a missing source path error = %v, want ErrSourcePathMissing", err)
	}
	if pkgs := mustPackages(t, o, "final"); len(pkgs) != 0 {
		t.Fatalf("Packages after rejected copies = %v, want no packages", pkgs)
	}
}

func TestCopyFileAttributesToSourceStage(t *testing.T) {
	o := newOrigin(t, 4)
	mustStage(t, o, "build")
	mustStage(t, o, "final")
	mustFile(t, o, "build", "app/core/lib.so", "pkg-a")
	mustCopy(t, o, "build", "final", "app/core/lib.so")

	edge := mustOrigin(t, o, "final", "app/core/lib.so")
	if edge.Local {
		t.Fatalf("copied file edge = %+v, want the copy attribution", edge)
	}
	if edge.Stage != "build" || edge.Path != "app/core/lib.so" {
		t.Fatalf("copied edge = %+v, want build/app/core/lib.so", edge)
	}
	if len(edge.Chain) != 1 || edge.Chain[0].Stage != "build" || edge.Chain[0].Path != "app/core/lib.so" {
		t.Fatalf("copied chain = %+v, want one step at build/app/core/lib.so", edge.Chain)
	}
	if got := strings.Join(mustPackages(t, o, "final"), ","); got != "pkg-a" {
		t.Fatalf("Packages(final) = %q, want pkg-a", got)
	}
	if stats := o.Stats(); stats.Files != 2 || stats.Copied != 1 || stats.Local != 1 {
		t.Fatalf("Stats = %+v, want two files, one copy and one local entry", stats)
	}
}

func TestCopyTwiceSecondSourceWins(t *testing.T) {
	o := newOrigin(t, 4)
	mustStage(t, o, "base")
	mustStage(t, o, "mid")
	mustStage(t, o, "final")
	mustFile(t, o, "base", "app/core/lib.so", "pkg-base")
	mustFile(t, o, "mid", "app/core/lib.so", "pkg-mid")

	mustCopy(t, o, "base", "final", "app/core/lib.so")
	mustCopy(t, o, "mid", "final", "app/core/lib.so")

	edge := mustOrigin(t, o, "final", "app/core/lib.so")
	if edge.Local || edge.Stage != "mid" || edge.Path != "app/core/lib.so" {
		t.Fatalf("edge after two copies = %+v, want a copy from mid", edge)
	}
	if len(edge.Chain) != 1 || edge.Chain[0].Stage != "mid" {
		t.Fatalf("chain after two copies = %+v, want the second source only", edge.Chain)
	}
	if got := strings.Join(mustPackages(t, o, "final"), ","); got != "pkg-mid" {
		t.Fatalf("Packages(final) after two copies = %q, want pkg-mid", got)
	}
	if stats := o.Stats(); stats.Copied != 1 {
		t.Fatalf("Stats.Copied after two copies = %d, want 1", stats.Copied)
	}
}

func TestOriginFollowsCopyChainToLocalIntroducer(t *testing.T) {
	o := newOrigin(t, 4)
	mustStage(t, o, "base")
	mustStage(t, o, "mid")
	mustStage(t, o, "final")
	mustFile(t, o, "base", "app/core/lib.so", "pkg-a")
	mustCopy(t, o, "base", "mid", "app/core/lib.so")
	mustCopy(t, o, "mid", "final", "app/core/lib.so")

	midEdge := mustOrigin(t, o, "mid", "app/core/lib.so")
	if midEdge.Local || midEdge.Stage != "base" || len(midEdge.Chain) != 1 {
		t.Fatalf("mid edge = %+v, want a single hop to base", midEdge)
	}

	finalEdge := mustOrigin(t, o, "final", "app/core/lib.so")
	if finalEdge.Local || finalEdge.Stage != "mid" || finalEdge.Path != "app/core/lib.so" {
		t.Fatalf("final edge = %+v, want a direct copy from mid", finalEdge)
	}
	if len(finalEdge.Chain) != 2 {
		t.Fatalf("final chain = %+v, want mid then base", finalEdge.Chain)
	}
	if finalEdge.Chain[0] != (impl.OriginStep{Stage: "mid", Path: "app/core/lib.so"}) {
		t.Fatalf("final chain[0] = %+v, want mid", finalEdge.Chain[0])
	}
	if finalEdge.Chain[1] != (impl.OriginStep{Stage: "base", Path: "app/core/lib.so"}) {
		t.Fatalf("final chain[1] = %+v, want base", finalEdge.Chain[1])
	}
	if got := strings.Join(mustPackages(t, o, "final"), ","); got != "pkg-a" {
		t.Fatalf("Packages(final) = %q, want pkg-a", got)
	}
}

func TestOriginUnknownStageAndMissingPath(t *testing.T) {
	o := newOrigin(t, 2)
	mustStage(t, o, "build")

	if _, err := o.Origin("ghost", "app/core/lib.so"); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("Origin on an unknown stage error = %v, want ErrStageNotFound", err)
	}
	if _, err := o.Origin("build", "app/core/lib.so"); !errors.Is(err, impl.ErrPackageNotFound) {
		t.Fatalf("Origin on a missing path error = %v, want ErrPackageNotFound", err)
	}
}

func TestPackagesListsReachablePackagesPerStage(t *testing.T) {
	o := newOrigin(t, 4)
	mustStage(t, o, "build")
	mustStage(t, o, "final")
	mustFile(t, o, "build", "app/core/a.so", "pkg-a")
	mustFile(t, o, "build", "app/core/b.so", "pkg-b")
	mustCopy(t, o, "build", "final", "app/core/a.so")
	mustCopy(t, o, "build", "final", "app/core/b.so")

	if got := strings.Join(mustPackages(t, o, "build"), ","); got != "pkg-a,pkg-b" {
		t.Fatalf("Packages(build) = %q, want pkg-a,pkg-b", got)
	}
	if got := strings.Join(mustPackages(t, o, "final"), ","); got != "pkg-a,pkg-b" {
		t.Fatalf("Packages(final) = %q, want pkg-a,pkg-b", got)
	}
	if _, err := o.Packages("ghost"); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("Packages on an unknown stage error = %v, want ErrStageNotFound", err)
	}
}

func TestUnreachableEmptyWhenNothingWasOmitted(t *testing.T) {
	o := newOrigin(t, 3)
	mustStage(t, o, "build")
	mustStage(t, o, "final")
	mustFile(t, o, "build", "app/core/lib.so", "pkg-a")
	mustCopy(t, o, "build", "final", "app/core/lib.so")

	if got, err := o.Unreachable("build"); err != nil || len(got) != 0 {
		t.Fatalf("Unreachable(build) = %v/%v, want an empty list", got, err)
	}
	if got, err := o.Unreachable("final"); err != nil || len(got) != 0 {
		t.Fatalf("Unreachable(final) = %v/%v, want an empty list", got, err)
	}
	if _, err := o.Unreachable("ghost"); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("Unreachable on an unknown stage error = %v, want ErrStageNotFound", err)
	}
}

func TestStagesAndLayersPreserveInsertionOrder(t *testing.T) {
	o := newOrigin(t, 4)
	mustStage(t, o, "build")
	mustStage(t, o, "final")
	mustFile(t, o, "build", "app/core/lib.so", "pkg-a")
	mustCopy(t, o, "build", "final", "app/core/lib.so")

	if got := strings.Join(o.Stages(), ","); got != "build,final" {
		t.Fatalf("Stages = %q, want build,final", got)
	}
	if got := strings.Join(o.ListLayers(), ","); got != "build,final" {
		t.Fatalf("ListLayers = %q, want build,final", got)
	}
}

func TestAuditEventsAppendForCopyAndLocalOverwrite(t *testing.T) {
	o := newOrigin(t, 3)
	mustStage(t, o, "build")
	mustStage(t, o, "final")
	mustFile(t, o, "build", "app/core/lib.so", "pkg-a")
	mustCopy(t, o, "build", "final", "app/core/lib.so")

	events := o.AuditEvents()
	if len(events) != 1 {
		t.Fatalf("audit length after a copy = %d, want 1", len(events))
	}
	if events[0].Kind != impl.AuditCopy || events[0].Stage != "final" || events[0].FromStage != "build" {
		t.Fatalf("copy event = %+v, want a build to final copy", events[0])
	}
	if events[0].Path != "app/core/lib.so" || events[0].Pkg != "pkg-a" || events[0].Seq != 1 {
		t.Fatalf("copy event = %+v, want path app/core/lib.so, pkg-a and seq 1", events[0])
	}

	mustFile(t, o, "build", "app/core/lib.so", "pkg-b")
	events = o.AuditEvents()
	if len(events) != 2 {
		t.Fatalf("audit length after an overwrite = %d, want 2", len(events))
	}
	if events[1].Kind != impl.AuditOverwrite || events[1].Stage != "build" || events[1].Pkg != "pkg-b" || events[1].Seq != 2 {
		t.Fatalf("overwrite event = %+v, want a build overwrite of pkg-b at seq 2", events[1])
	}

	events[0].Kind = "tampered"
	if again := o.AuditEvents(); again[0].Kind != impl.AuditCopy {
		t.Fatalf("AuditEvents returned shared storage; first kind = %q", again[0].Kind)
	}
}

func TestValidateAcceptsConsistentGraphWithoutMutation(t *testing.T) {
	o := newOrigin(t, 4)
	mustStage(t, o, "build")
	mustStage(t, o, "mid")
	mustStage(t, o, "final")
	mustFile(t, o, "build", "app/core/lib.so", "pkg-a")
	mustCopy(t, o, "build", "mid", "app/core/lib.so")
	mustCopy(t, o, "mid", "final", "app/core/lib.so")

	before := o.Stats()
	if err := o.Validate(); err != nil {
		t.Fatalf("Validate on a consistent graph failed: %v", err)
	}
	if after := o.Stats(); after != before {
		t.Fatalf("Validate changed stats from %+v to %+v", before, after)
	}
	if got := strings.Join(o.Stages(), ","); got != "build,mid,final" {
		t.Fatalf("Stages after Validate = %q, want build,mid,final", got)
	}
}

func TestSnapshotRestoreRoundTripIdempotentAndRejectsTampered(t *testing.T) {
	o := newOrigin(t, 5)
	mustStage(t, o, "build")
	mustStage(t, o, "mid")
	mustStage(t, o, "final")
	mustFile(t, o, "build", "app/core/lib.so", "pkg-a")
	mustFile(t, o, "build", "app/data/state.bin", "pkg-b")
	mustCopy(t, o, "build", "mid", "app/core/lib.so")
	mustCopy(t, o, "mid", "final", "app/core/lib.so")
	mustCopy(t, o, "build", "final", "app/data/state.bin")

	snap, err := o.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Stages) != 3 || len(snap.Files) != 5 || len(snap.Audits) != 3 {
		t.Fatalf("snapshot shape = %d stages/%d files/%d audits, want 3/5/3", len(snap.Stages), len(snap.Files), len(snap.Audits))
	}

	restored := newOrigin(t, 5)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := strings.Join(restored.Stages(), ","); got != "build,mid,final" {
		t.Fatalf("restored Stages = %q, want build,mid,final", got)
	}
	if before, after := o.Stats(), restored.Stats(); before != after {
		t.Fatalf("restored Stats = %+v, want %+v", after, before)
	}
	if got := strings.Join(mustPackages(t, restored, "final"), ","); got != "pkg-a,pkg-b" {
		t.Fatalf("restored Packages(final) = %q, want pkg-a,pkg-b", got)
	}
	chain := mustOrigin(t, restored, "final", "app/core/lib.so")
	if len(chain.Chain) != 2 || chain.Chain[0].Stage != "mid" || chain.Chain[1].Stage != "build" {
		t.Fatalf("restored chain = %+v, want mid then base", chain.Chain)
	}
	if before, after := len(o.AuditEvents()), len(restored.AuditEvents()); before != after {
		t.Fatalf("restored audit length = %d, want %d", after, before)
	}

	if err := restored.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if before, after := o.Stats(), restored.Stats(); before != after {
		t.Fatalf("Stats after repeated Restore = %+v, want %+v", after, before)
	}

	bad := snap
	bad.Files = append([]impl.FileRecord(nil), snap.Files...)
	tampered := false
	for i := range bad.Files {
		if !bad.Files[i].Local {
			bad.Files[i].FromStage = "ghost"
			tampered = true
			break
		}
	}
	if !tampered {
		t.Fatal("snapshot has no copied file to tamper with")
	}
	if err := restored.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot with a missing source stage error = %v, want ErrInvalidSnapshot", err)
	}
	if before, after := o.Stats(), restored.Stats(); before != after {
		t.Fatalf("Stats after rejected Restore = %+v, want %+v", after, before)
	}
	if got := strings.Join(restored.Stages(), ","); got != "build,mid,final" {
		t.Fatalf("Stages after rejected Restore = %q, want build,mid,final", got)
	}
}

func TestConcurrentCopyAndQueriesStayConsistent(t *testing.T) {
	o := newOrigin(t, 8)
	mustStage(t, o, "build")
	mustStage(t, o, "final")
	mustFile(t, o, "build", "app/core/a.so", "pkg-a")
	mustFile(t, o, "build", "app/core/b.so", "pkg-a")
	mustFile(t, o, "build", "app/core/c.so", "pkg-b")

	const readers = 8
	const loops = 100
	start := make(chan struct{})
	errs := make(chan error, readers+1)
	var wg sync.WaitGroup

	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				if _, err := o.Origin("build", "app/core/a.so"); err != nil {
					errs <- err
					return
				}
				if _, err := o.Packages("final"); err != nil {
					errs <- err
					return
				}
				_ = o.Stats()
				_ = o.AuditEvents()
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for _, p := range []string{"app/core/a.so", "app/core/b.so", "app/core/c.so"} {
			if err := o.CopyFile("build", "final", p); err != nil {
				errs <- err
				return
			}
		}
	}()

	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent access failed: %v", err)
	}

	if got := strings.Join(mustPackages(t, o, "final"), ","); got != "pkg-a,pkg-b" {
		t.Fatalf("final Packages = %q, want pkg-a,pkg-b", got)
	}
	edge := mustOrigin(t, o, "final", "app/core/a.so")
	if edge.Local || edge.Stage != "build" {
		t.Fatalf("final edge = %+v, want a copy from build", edge)
	}
	stats := o.Stats()
	if stats.Stages != 2 || stats.Files != 6 || stats.Local != 3 || stats.Copied != 3 || stats.Audits != 3 {
		t.Fatalf("Stats = %+v, want 2 stages/6 files/3 local/3 copied/3 audits", stats)
	}
}
