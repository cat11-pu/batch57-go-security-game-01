package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-08"
)

func sampleConfig() impl.Config {
	return impl.Config{
		Buses: []string{"music", "sfx", "voice"},
		Bindings: []impl.Binding{
			{VoiceID: "v1", Bus: "music"},
			{VoiceID: "v2", Bus: "music"},
			{VoiceID: "v3", Bus: "sfx"},
		},
	}
}

func newManager(t *testing.T) *impl.BusRebindTxn {
	t.Helper()
	m := impl.NewBusRebindTxn(sampleConfig())
	if m == nil {
		t.Fatal("NewBusRebindTxn returned nil")
	}
	return m
}

func mustBegin(t *testing.T, m *impl.BusRebindTxn, voiceID, from, to string) string {
	t.Helper()
	id, err := m.Begin(voiceID, from, to)
	if err != nil {
		t.Fatalf("Begin(%q, %q, %q) failed: %v", voiceID, from, to, err)
	}
	if id == "" {
		t.Fatalf("Begin(%q, %q, %q) returned an empty transaction number", voiceID, from, to)
	}
	return id
}

func rewriteSnapshotCount(t *testing.T, data []byte, bus string, value int) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("snapshot does not decode as a JSON object: %v", err)
	}
	counts, ok := doc["counts"].(map[string]any)
	if !ok {
		t.Fatalf("snapshot carries no counts object: %s", string(data))
	}
	if _, ok := counts[bus]; !ok {
		t.Fatalf("snapshot counts do not mention bus %q", bus)
	}
	counts[bus] = float64(value)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("re-encoding the snapshot failed: %v", err)
	}
	return out
}

func rewriteSnapshotBinding(t *testing.T, data []byte, voiceID, bus string) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("snapshot does not decode as a JSON object: %v", err)
	}
	bindings, ok := doc["bindings"].(map[string]any)
	if !ok {
		t.Fatalf("snapshot carries no bindings object: %s", string(data))
	}
	bindings[voiceID] = bus
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("re-encoding the snapshot failed: %v", err)
	}
	return out
}

func TestConfigSeedsBusesAndBindings(t *testing.T) {
	m := newManager(t)
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) = %q/%v, want music/true", bus, ok)
	}
	if bus, ok := m.Binding("v2"); !ok || bus != "music" {
		t.Fatalf("Binding(v2) = %q/%v, want music/true", bus, ok)
	}
	if bus, ok := m.Binding("v3"); !ok || bus != "sfx" {
		t.Fatalf("Binding(v3) = %q/%v, want sfx/true", bus, ok)
	}
	if bus, ok := m.Binding("v9"); ok {
		t.Fatalf("Binding(v9) = %q/%v, want no binding", bus, ok)
	}
	if got := m.BindCount("music"); got != 2 {
		t.Fatalf("BindCount(music) = %d, want 2", got)
	}
	if got := m.BindCount("sfx"); got != 1 {
		t.Fatalf("BindCount(sfx) = %d, want 1", got)
	}
	if got := m.BindCount("voice"); got != 0 {
		t.Fatalf("BindCount(voice) = %d, want 0", got)
	}
	if got := m.BindCount("unused"); got != 0 {
		t.Fatalf("BindCount(unused) = %d, want 0", got)
	}
	stats := m.Stats()
	if stats.Buses != 3 || stats.Voices != 3 || stats.Retiring != 0 {
		t.Fatalf("Stats = %+v, want three buses and three voices", stats)
	}
	if stats.Pending != 0 || stats.Committed != 0 || stats.RolledBack != 0 || stats.Denied != 0 {
		t.Fatalf("Stats = %+v, want no transaction activity", stats)
	}
}

func TestRetireMarksBusAndBlocksItAsTarget(t *testing.T) {
	m := newManager(t)
	if err := m.Retire(""); !errors.Is(err, impl.ErrBusInvalid) {
		t.Fatalf("Retire with a blank bus error = %v, want ErrBusInvalid", err)
	}
	if err := m.Retire("unused"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Retire of an unknown bus error = %v, want ErrBusNotFound", err)
	}
	if err := m.Retire("sfx"); err != nil {
		t.Fatalf("Retire(sfx) failed: %v", err)
	}
	if err := m.Retire("sfx"); err != nil {
		t.Fatalf("repeated Retire(sfx) failed: %v", err)
	}
	if stats := m.Stats(); stats.Retiring != 1 {
		t.Fatalf("Stats after Retire = %+v, want one retiring bus", stats)
	}

	// A voice that sits on a retiring bus can still be moved away from it.
	away := mustBegin(t, m, "v3", "sfx", "voice")
	if err := m.Reserve(away); err != nil {
		t.Fatalf("Reserve towards an active target failed: %v", err)
	}
	if bus, ok := m.Binding("v3"); !ok || bus != "sfx" {
		t.Fatalf("Binding(v3) after Reserve = %q/%v, want the untouched sfx binding", bus, ok)
	}

	// A retiring target refuses the reservation and keeps every binding.
	blocked := mustBegin(t, m, "v1", "music", "sfx")
	if err := m.Reserve(blocked); !errors.Is(err, impl.ErrTargetRetiring) {
		t.Fatalf("Reserve towards a retiring target error = %v, want ErrTargetRetiring", err)
	}
	if state, err := m.TxnState(blocked); err != nil || state != impl.TxnCreated {
		t.Fatalf("state after a refused reservation = %q/%v, want %q", state, err, impl.TxnCreated)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after the refused reservation = %q/%v, want music", bus, ok)
	}
	if got := m.BindCount("music"); got != 2 {
		t.Fatalf("BindCount(music) after the refused reservation = %d, want 2", got)
	}
	if got := m.BindCount("sfx"); got != 1 {
		t.Fatalf("BindCount(sfx) after the refused reservation = %d, want 1", got)
	}
	if err := m.Rollback(blocked); err != nil {
		t.Fatalf("Rollback of the refused transaction failed: %v", err)
	}
	if state, err := m.TxnState(blocked); err != nil || state != impl.TxnRolledBack {
		t.Fatalf("state after Rollback = %q/%v, want %q", state, err, impl.TxnRolledBack)
	}
}

func TestBeginRejectsUnboundVoiceAndSourceMismatch(t *testing.T) {
	m := newManager(t)
	if _, err := m.Begin("", "music", "sfx"); !errors.Is(err, impl.ErrVoiceUnbound) {
		t.Fatalf("Begin with a blank voice error = %v, want ErrVoiceUnbound", err)
	}
	if _, err := m.Begin("v9", "music", "sfx"); !errors.Is(err, impl.ErrVoiceUnbound) {
		t.Fatalf("Begin for an unbound voice error = %v, want ErrVoiceUnbound", err)
	}
	if _, err := m.Begin("v1", "sfx", "voice"); !errors.Is(err, impl.ErrVoiceUnbound) {
		t.Fatalf("Begin with a wrong source bus error = %v, want ErrVoiceUnbound", err)
	}
	if views := m.Pending(); len(views) != 0 {
		t.Fatalf("Pending after rejected Begins = %+v, want no open transaction", views)
	}
	if stats := m.Stats(); stats.Pending != 0 {
		t.Fatalf("Stats after rejected Begins = %+v, want no open transaction", stats)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after rejected Begins = %q/%v, want music", bus, ok)
	}
}

func TestBeginRejectsBlankAndUnknownBusNames(t *testing.T) {
	m := newManager(t)
	if _, err := m.Begin("v1", "", "sfx"); !errors.Is(err, impl.ErrBusInvalid) {
		t.Fatalf("Begin with a blank source bus error = %v, want ErrBusInvalid", err)
	}
	if _, err := m.Begin("v1", "music", ""); !errors.Is(err, impl.ErrBusInvalid) {
		t.Fatalf("Begin with a blank target bus error = %v, want ErrBusInvalid", err)
	}
	if _, err := m.Begin("v1", "music", "unused"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Begin towards an unknown bus error = %v, want ErrBusNotFound", err)
	}
	if views := m.Pending(); len(views) != 0 {
		t.Fatalf("Pending after rejected Begins = %+v, want no open transaction", views)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after rejected Begins = %q/%v, want music", bus, ok)
	}
}

func TestReserveOnActiveTargetKeepsOriginalBinding(t *testing.T) {
	m := newManager(t)
	id := mustBegin(t, m, "v1", "music", "sfx")
	views := m.Pending()
	if len(views) != 1 {
		t.Fatalf("Pending after Begin = %+v, want one open transaction", views)
	}
	view := views[0]
	if view.TxnID != id || view.VoiceID != "v1" || view.From != "music" || view.To != "sfx" {
		t.Fatalf("pending view = %+v, want %q moving v1 from music to sfx", view, id)
	}
	if view.State != impl.TxnCreated {
		t.Fatalf("pending view state = %q, want %q", view.State, impl.TxnCreated)
	}

	if err := m.Reserve(id); err != nil {
		t.Fatalf("Reserve failed: %v", err)
	}
	if state, err := m.TxnState(id); err != nil || state != impl.TxnReserved {
		t.Fatalf("state after Reserve = %q/%v, want %q", state, err, impl.TxnReserved)
	}
	views = m.Pending()
	if len(views) != 1 || views[0].TxnID != id || views[0].State != impl.TxnReserved {
		t.Fatalf("Pending after Reserve = %+v, want the reserved transaction", views)
	}

	// The reservation holds a slot; it must not move the binding or the
	// reported counts.
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after Reserve = %q/%v, want music", bus, ok)
	}
	if got := m.BindCount("music"); got != 2 {
		t.Fatalf("BindCount(music) after Reserve = %d, want 2", got)
	}
	if got := m.BindCount("sfx"); got != 1 {
		t.Fatalf("BindCount(sfx) after Reserve = %d, want 1", got)
	}
	if err := m.Reserve(id); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("repeated Reserve error = %v, want ErrTxnState", err)
	}
}

func TestReserveOnRetiringTargetStopsAtCreated(t *testing.T) {
	m := newManager(t)
	if err := m.Retire("sfx"); err != nil {
		t.Fatalf("Retire(sfx) failed: %v", err)
	}
	id := mustBegin(t, m, "v1", "music", "sfx")
	if err := m.Reserve(id); !errors.Is(err, impl.ErrTargetRetiring) {
		t.Fatalf("Reserve towards a retiring target error = %v, want ErrTargetRetiring", err)
	}
	if state, err := m.TxnState(id); err != nil || state != impl.TxnCreated {
		t.Fatalf("state after the refused reservation = %q/%v, want %q", state, err, impl.TxnCreated)
	}
	views := m.Pending()
	if len(views) != 1 || views[0].TxnID != id || views[0].State != impl.TxnCreated {
		t.Fatalf("Pending after the refused reservation = %+v, want the open transaction", views)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after the refused reservation = %q/%v, want music", bus, ok)
	}
	if got := m.BindCount("music"); got != 2 {
		t.Fatalf("BindCount(music) after the refused reservation = %d, want 2", got)
	}
	if got := m.BindCount("sfx"); got != 1 {
		t.Fatalf("BindCount(sfx) after the refused reservation = %d, want 1", got)
	}

	// The transaction is still open, so it can be given up cleanly.
	if err := m.Rollback(id); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if state, err := m.TxnState(id); err != nil || state != impl.TxnRolledBack {
		t.Fatalf("state after Rollback = %q/%v, want %q", state, err, impl.TxnRolledBack)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after Rollback = %q/%v, want music", bus, ok)
	}
	if stats := m.Stats(); stats.Pending != 0 || stats.RolledBack != 1 {
		t.Fatalf("Stats after Rollback = %+v, want one rolled-back transaction", stats)
	}
}

func TestCommitMovesBindingAndCountsTogether(t *testing.T) {
	m := newManager(t)
	id := mustBegin(t, m, "v1", "music", "sfx")
	if err := m.Reserve(id); err != nil {
		t.Fatalf("Reserve failed: %v", err)
	}
	if err := m.Commit(id); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "sfx" {
		t.Fatalf("Binding(v1) after Commit = %q/%v, want sfx", bus, ok)
	}
	if got := m.BindCount("music"); got != 1 {
		t.Fatalf("BindCount(music) after Commit = %d, want 1", got)
	}
	if got := m.BindCount("sfx"); got != 2 {
		t.Fatalf("BindCount(sfx) after Commit = %d, want 2", got)
	}
	if state, err := m.TxnState(id); err != nil || state != impl.TxnCommitted {
		t.Fatalf("state after Commit = %q/%v, want %q", state, err, impl.TxnCommitted)
	}
	if views := m.Pending(); len(views) != 0 {
		t.Fatalf("Pending after Commit = %+v, want no open transaction", views)
	}
	stats := m.Stats()
	if stats.Voices != 3 || stats.Pending != 0 || stats.Committed != 1 || stats.RolledBack != 0 {
		t.Fatalf("Stats after Commit = %+v, want one committed transaction", stats)
	}

	// A committed transaction never moves again.
	if err := m.Commit(id); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("repeated Commit error = %v, want ErrTxnState", err)
	}
	if err := m.Reserve(id); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("Reserve on a committed transaction error = %v, want ErrTxnState", err)
	}
	if err := m.Rollback(id); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("Rollback of a committed transaction error = %v, want ErrTxnState", err)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "sfx" {
		t.Fatalf("Binding(v1) after rejected repeats = %q/%v, want sfx", bus, ok)
	}
}

func TestRollbackRestoresOriginalBindingIdempotently(t *testing.T) {
	m := newManager(t)
	id := mustBegin(t, m, "v2", "music", "voice")
	if err := m.Reserve(id); err != nil {
		t.Fatalf("Reserve failed: %v", err)
	}
	if err := m.Rollback(id); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if bus, ok := m.Binding("v2"); !ok || bus != "music" {
		t.Fatalf("Binding(v2) after Rollback = %q/%v, want music", bus, ok)
	}
	if got := m.BindCount("music"); got != 2 {
		t.Fatalf("BindCount(music) after Rollback = %d, want 2", got)
	}
	if got := m.BindCount("voice"); got != 0 {
		t.Fatalf("BindCount(voice) after Rollback = %d, want 0", got)
	}
	if err := m.Rollback(id); err != nil {
		t.Fatalf("repeated Rollback failed: %v", err)
	}
	if bus, ok := m.Binding("v2"); !ok || bus != "music" {
		t.Fatalf("Binding(v2) after repeated Rollback = %q/%v, want music", bus, ok)
	}
	if got := m.BindCount("music"); got != 2 {
		t.Fatalf("BindCount(music) after repeated Rollback = %d, want 2", got)
	}
	if got := m.BindCount("voice"); got != 0 {
		t.Fatalf("BindCount(voice) after repeated Rollback = %d, want 0", got)
	}
	if state, err := m.TxnState(id); err != nil || state != impl.TxnRolledBack {
		t.Fatalf("state after repeated Rollback = %q/%v, want %q", state, err, impl.TxnRolledBack)
	}
	if stats := m.Stats(); stats.RolledBack != 1 || stats.Committed != 0 || stats.Pending != 0 {
		t.Fatalf("Stats after repeated Rollback = %+v, want exactly one rollback", stats)
	}

	// A transaction that never held a slot can be given up as well.
	open := mustBegin(t, m, "v1", "music", "sfx")
	if err := m.Rollback(open); err != nil {
		t.Fatalf("Rollback of an unreserved transaction failed: %v", err)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after Rollback = %q/%v, want music", bus, ok)
	}
	if stats := m.Stats(); stats.RolledBack != 2 || stats.Committed != 0 {
		t.Fatalf("Stats after the second Rollback = %+v, want two rollbacks", stats)
	}
	if err := m.Reserve(id); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("Reserve on a rolled-back transaction error = %v, want ErrTxnState", err)
	}
}

func TestCommitRejectsDuplicateHandleOnTarget(t *testing.T) {
	m := newManager(t)
	// The voice already sits on the target bus, so landing the move would
	// place a second binding of the same handle on that bus.
	id := mustBegin(t, m, "v1", "music", "music")
	if err := m.Reserve(id); err != nil {
		t.Fatalf("Reserve of a same-bus move failed: %v", err)
	}
	err := m.Commit(id)
	if !errors.Is(err, impl.ErrAlreadyBound) {
		t.Fatalf("Commit of a same-bus move error = %v, want ErrAlreadyBound", err)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after the refused commit = %q/%v, want music", bus, ok)
	}
	if got := m.BindCount("music"); got != 2 {
		t.Fatalf("BindCount(music) after the refused commit = %d, want 2", got)
	}
	if got := m.BindCount("sfx"); got != 1 {
		t.Fatalf("BindCount(sfx) after the refused commit = %d, want 1", got)
	}
	if state, err := m.TxnState(id); err != nil || state != impl.TxnRolledBack {
		t.Fatalf("state after the refused commit = %q/%v, want %q", state, err, impl.TxnRolledBack)
	}
	if views := m.Pending(); len(views) != 0 {
		t.Fatalf("Pending after the refused commit = %+v, want no open transaction", views)
	}
	if stats := m.Stats(); stats.Committed != 0 || stats.RolledBack != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after the refused commit = %+v, want one rollback and no commit", stats)
	}
}

func TestSettledAndOvertakenTransactionsAreRejected(t *testing.T) {
	m := newManager(t)
	older := mustBegin(t, m, "v1", "music", "sfx")
	newer := mustBegin(t, m, "v2", "music", "voice")
	if err := m.Reserve(newer); err != nil {
		t.Fatalf("Reserve of the newer transaction failed: %v", err)
	}
	if err := m.Commit(newer); err != nil {
		t.Fatalf("Commit of the newer transaction failed: %v", err)
	}

	// The older transaction was overtaken by a newer one that settled.
	if err := m.Reserve(older); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("Reserve on the overtaken transaction error = %v, want ErrTxnState", err)
	}
	if err := m.Commit(older); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("Commit on the overtaken transaction error = %v, want ErrTxnState", err)
	}
	if state, err := m.TxnState(older); err != nil || state != impl.TxnCreated {
		t.Fatalf("state of the overtaken transaction = %q/%v, want %q", state, err, impl.TxnCreated)
	}

	// A settled transaction never moves again.
	if err := m.Commit(newer); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("repeated Commit error = %v, want ErrTxnState", err)
	}
	if err := m.Reserve(newer); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("Reserve on a committed transaction error = %v, want ErrTxnState", err)
	}
	if err := m.Rollback(newer); !errors.Is(err, impl.ErrTxnState) {
		t.Fatalf("Rollback of a committed transaction error = %v, want ErrTxnState", err)
	}

	// The overtaken transaction can still be closed.
	if err := m.Rollback(older); err != nil {
		t.Fatalf("Rollback of the overtaken transaction failed: %v", err)
	}
	if state, err := m.TxnState(older); err != nil || state != impl.TxnRolledBack {
		t.Fatalf("state after closing the overtaken transaction = %q/%v, want %q", state, err, impl.TxnRolledBack)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after closing the overtaken transaction = %q/%v, want music", bus, ok)
	}
	if bus, ok := m.Binding("v2"); !ok || bus != "voice" {
		t.Fatalf("Binding(v2) after Commit = %q/%v, want voice", bus, ok)
	}
	if stats := m.Stats(); stats.Committed != 1 || stats.RolledBack != 1 || stats.Pending != 0 {
		t.Fatalf("Stats = %+v, want one commit, one rollback and nothing open", stats)
	}
}

func TestPendingListsOpenTransactionsInCreationOrder(t *testing.T) {
	m := newManager(t)
	first := mustBegin(t, m, "v1", "music", "sfx")
	second := mustBegin(t, m, "v2", "music", "voice")
	third := mustBegin(t, m, "v3", "sfx", "music")
	views := m.Pending()
	if len(views) != 3 {
		t.Fatalf("Pending = %+v, want three open transactions", views)
	}
	if views[0].TxnID != first || views[1].TxnID != second || views[2].TxnID != third {
		t.Fatalf("Pending order = %q, %q, %q, want %q, %q, %q", views[0].TxnID, views[1].TxnID, views[2].TxnID, first, second, third)
	}
	if views[0].Seq >= views[1].Seq || views[1].Seq >= views[2].Seq {
		t.Fatalf("Pending sequence = %d, %d, %d, want strictly ascending", views[0].Seq, views[1].Seq, views[2].Seq)
	}
	if views[0].VoiceID != "v1" || views[1].VoiceID != "v2" || views[2].VoiceID != "v3" {
		t.Fatalf("Pending voices = %q, %q, %q, want v1, v2, v3", views[0].VoiceID, views[1].VoiceID, views[2].VoiceID)
	}
	if err := m.Reserve(second); err != nil {
		t.Fatalf("Reserve of the middle transaction failed: %v", err)
	}
	views = m.Pending()
	if len(views) != 3 || views[1].TxnID != second || views[1].State != impl.TxnReserved {
		t.Fatalf("Pending after Reserve = %+v, want the reserved middle transaction in place", views)
	}

	// Unknown transaction numbers are reported by every entry point.
	if _, err := m.TxnState("missing"); !errors.Is(err, impl.ErrTxnNotFound) {
		t.Fatalf("TxnState of an unknown transaction error = %v, want ErrTxnNotFound", err)
	}
	if err := m.Reserve("missing"); !errors.Is(err, impl.ErrTxnNotFound) {
		t.Fatalf("Reserve of an unknown transaction error = %v, want ErrTxnNotFound", err)
	}
	if err := m.Commit("missing"); !errors.Is(err, impl.ErrTxnNotFound) {
		t.Fatalf("Commit of an unknown transaction error = %v, want ErrTxnNotFound", err)
	}
	if err := m.Rollback("missing"); !errors.Is(err, impl.ErrTxnNotFound) {
		t.Fatalf("Rollback of an unknown transaction error = %v, want ErrTxnNotFound", err)
	}

	// Closing every open transaction empties the list.
	if err := m.Rollback(third); err != nil {
		t.Fatalf("Rollback of the third transaction failed: %v", err)
	}
	if err := m.Rollback(first); err != nil {
		t.Fatalf("Rollback of the first transaction failed: %v", err)
	}
	if err := m.Rollback(second); err != nil {
		t.Fatalf("Rollback of the second transaction failed: %v", err)
	}
	if views := m.Pending(); len(views) != 0 {
		t.Fatalf("Pending after closing every transaction = %+v, want none", views)
	}
	if stats := m.Stats(); stats.RolledBack != 3 || stats.Pending != 0 {
		t.Fatalf("Stats after closing every transaction = %+v, want three rollbacks", stats)
	}
}

func TestConcurrentCommitsOfStaleAndFreshTransaction(t *testing.T) {
	m := newManager(t)
	stale := mustBegin(t, m, "v1", "music", "sfx")
	if err := m.Rollback(stale); err != nil {
		t.Fatalf("Rollback of the first transaction failed: %v", err)
	}
	fresh := mustBegin(t, m, "v1", "music", "voice")
	if err := m.Reserve(fresh); err != nil {
		t.Fatalf("Reserve of the fresh transaction failed: %v", err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var staleErr, freshErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		staleErr = m.Commit(stale)
	}()
	go func() {
		defer wg.Done()
		<-start
		freshErr = m.Commit(fresh)
	}()
	close(start)
	wg.Wait()

	if !errors.Is(staleErr, impl.ErrTxnState) {
		t.Fatalf("Commit of the settled transaction error = %v, want ErrTxnState", staleErr)
	}
	if freshErr != nil {
		t.Fatalf("Commit of the fresh transaction failed: %v", freshErr)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "voice" {
		t.Fatalf("Binding(v1) after the race = %q/%v, want voice", bus, ok)
	}
	if got := m.BindCount("music"); got != 1 {
		t.Fatalf("BindCount(music) after the race = %d, want 1", got)
	}
	if got := m.BindCount("voice"); got != 1 {
		t.Fatalf("BindCount(voice) after the race = %d, want 1", got)
	}
	if stats := m.Stats(); stats.Committed != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after the race = %+v, want exactly one commit", stats)
	}
}

func TestConcurrentReadersSeeOneBindingPerVoice(t *testing.T) {
	voices := []string{"v1", "v2", "v3", "v4", "v5", "v6"}
	cfg := impl.Config{Buses: []string{"music", "sfx"}}
	for _, voice := range voices {
		cfg.Bindings = append(cfg.Bindings, impl.Binding{VoiceID: voice, Bus: "music"})
	}
	m := impl.NewBusRebindTxn(cfg)
	if m == nil {
		t.Fatal("NewBusRebindTxn returned nil")
	}
	ids := make([]string, 0, len(voices))
	for _, voice := range voices {
		id := mustBegin(t, m, voice, "music", "sfx")
		if err := m.Reserve(id); err != nil {
			t.Fatalf("Reserve for %q failed: %v", voice, err)
		}
		ids = append(ids, id)
	}

	const readers = 4
	const loops = 120
	var wg sync.WaitGroup
	var mu sync.Mutex
	var problems []string
	record := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	start := make(chan struct{})
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lastMusic := len(voices)
			lastSFX := 0
			for round := 0; round < loops; round++ {
				for _, voice := range voices {
					bus, ok := m.Binding(voice)
					if !ok {
						record("voice %s had no binding at all", voice)
						continue
					}
					if bus != "music" && bus != "sfx" {
						record("voice %s reported on unknown bus %q", voice, bus)
					}
				}
				music := m.BindCount("music")
				sfx := m.BindCount("sfx")
				if music < 0 || music > len(voices) {
					record("music count out of range: %d", music)
				}
				if sfx < 0 || sfx > len(voices) {
					record("sfx count out of range: %d", sfx)
				}
				if music > lastMusic {
					record("music count grew from %d to %d while voices only leave it", lastMusic, music)
				}
				if sfx < lastSFX {
					record("sfx count shrank from %d to %d while voices only join it", lastSFX, sfx)
				}
				lastMusic = music
				lastSFX = sfx
				runtime.Gosched()
			}
		}()
	}
	close(start)
	for _, id := range ids {
		if err := m.Commit(id); err != nil {
			wg.Wait()
			t.Fatalf("Commit failed while readers observed the moves: %v", err)
		}
	}
	wg.Wait()
	if len(problems) != 0 {
		t.Fatalf("readers saw %d inconsistent readings, first: %s", len(problems), problems[0])
	}
	if got := m.BindCount("music"); got != 0 {
		t.Fatalf("BindCount(music) after every move = %d, want 0", got)
	}
	if got := m.BindCount("sfx"); got != len(voices) {
		t.Fatalf("BindCount(sfx) after every move = %d, want %d", got, len(voices))
	}
	for _, voice := range voices {
		if bus, ok := m.Binding(voice); !ok || bus != "sfx" {
			t.Fatalf("Binding(%s) after every move = %q/%v, want sfx", voice, bus, ok)
		}
	}
	if stats := m.Stats(); stats.Committed != len(voices) || stats.Pending != 0 {
		t.Fatalf("Stats after every move = %+v, want %d commits", stats, len(voices))
	}
}

func TestSnapshotRestoreKeepsPendingAndCounts(t *testing.T) {
	m := newManager(t)
	first := mustBegin(t, m, "v1", "music", "sfx")
	if err := m.Reserve(first); err != nil {
		t.Fatalf("Reserve failed: %v", err)
	}
	second := mustBegin(t, m, "v2", "music", "voice")
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := m.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after the rejected Restore = %q/%v, want music", bus, ok)
	}
	if views := m.Pending(); len(views) != 2 {
		t.Fatalf("Pending after the rejected Restore = %+v, want two open transactions", views)
	}

	restored := impl.NewBusRebindTxn(impl.Config{})
	if restored == nil {
		t.Fatal("NewBusRebindTxn returned nil")
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if bus, ok := restored.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("restored Binding(v1) = %q/%v, want music", bus, ok)
	}
	if bus, ok := restored.Binding("v2"); !ok || bus != "music" {
		t.Fatalf("restored Binding(v2) = %q/%v, want music", bus, ok)
	}
	if bus, ok := restored.Binding("v3"); !ok || bus != "sfx" {
		t.Fatalf("restored Binding(v3) = %q/%v, want sfx", bus, ok)
	}
	if got := restored.BindCount("music"); got != 2 {
		t.Fatalf("restored BindCount(music) = %d, want 2", got)
	}
	if got := restored.BindCount("sfx"); got != 1 {
		t.Fatalf("restored BindCount(sfx) = %d, want 1", got)
	}
	if got := restored.BindCount("voice"); got != 0 {
		t.Fatalf("restored BindCount(voice) = %d, want 0", got)
	}
	views := restored.Pending()
	if len(views) != 2 || views[0].TxnID != first || views[1].TxnID != second {
		t.Fatalf("restored Pending = %+v, want %q then %q", views, first, second)
	}
	if views[0].State != impl.TxnReserved || views[1].State != impl.TxnCreated {
		t.Fatalf("restored pending states = %q, %q, want reserved then created", views[0].State, views[1].State)
	}
	if stats := restored.Stats(); stats.Buses != 3 || stats.Voices != 3 || stats.Pending != 2 {
		t.Fatalf("restored Stats = %+v, want three buses, three voices and two open transactions", stats)
	}

	// Open transactions keep working after the restore.
	if err := restored.Commit(first); err != nil {
		t.Fatalf("Commit after Restore failed: %v", err)
	}
	if bus, ok := restored.Binding("v1"); !ok || bus != "sfx" {
		t.Fatalf("Binding(v1) after restored Commit = %q/%v, want sfx", bus, ok)
	}
	if err := restored.Rollback(second); err != nil {
		t.Fatalf("Rollback after Restore failed: %v", err)
	}
	if bus, ok := restored.Binding("v2"); !ok || bus != "music" {
		t.Fatalf("Binding(v2) after restored Rollback = %q/%v, want music", bus, ok)
	}
	if got := restored.BindCount("music"); got != 1 {
		t.Fatalf("BindCount(music) after restored steps = %d, want 1", got)
	}
	if got := restored.BindCount("sfx"); got != 2 {
		t.Fatalf("BindCount(sfx) after restored steps = %d, want 2", got)
	}
	if stats := restored.Stats(); stats.Committed != 1 || stats.RolledBack != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after restored steps = %+v, want one commit and one rollback", stats)
	}
}

func TestRestoreRejectsInconsistentCountsAndKeepsState(t *testing.T) {
	m := newManager(t)
	id := mustBegin(t, m, "v1", "music", "sfx")
	if err := m.Reserve(id); err != nil {
		t.Fatalf("Reserve failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	broken := rewriteSnapshotCount(t, data, "music", 5)
	if err := m.Restore(broken); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a tampered count error = %v, want ErrInvalidSnapshot", err)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "music" {
		t.Fatalf("Binding(v1) after the rejected Restore = %q/%v, want music", bus, ok)
	}
	if got := m.BindCount("music"); got != 2 {
		t.Fatalf("BindCount(music) after the rejected Restore = %d, want 2", got)
	}
	if state, err := m.TxnState(id); err != nil || state != impl.TxnReserved {
		t.Fatalf("state after the rejected Restore = %q/%v, want %q", state, err, impl.TxnReserved)
	}
	if views := m.Pending(); len(views) != 1 || views[0].TxnID != id {
		t.Fatalf("Pending after the rejected Restore = %+v, want %q", views, id)
	}

	unknownBus := rewriteSnapshotBinding(t, data, "v1", "unused")
	if err := m.Restore(unknownBus); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a binding to an unknown bus error = %v, want ErrInvalidSnapshot", err)
	}
	if got := m.BindCount("music"); got != 2 {
		t.Fatalf("BindCount(music) after the second rejected Restore = %d, want 2", got)
	}

	if err := m.Restore(data); err != nil {
		t.Fatalf("Restore of the original snapshot failed: %v", err)
	}
	if state, err := m.TxnState(id); err != nil || state != impl.TxnReserved {
		t.Fatalf("state after the valid Restore = %q/%v, want %q", state, err, impl.TxnReserved)
	}
	if err := m.Commit(id); err != nil {
		t.Fatalf("Commit after the valid Restore failed: %v", err)
	}
	if bus, ok := m.Binding("v1"); !ok || bus != "sfx" {
		t.Fatalf("Binding(v1) after the restored Commit = %q/%v, want sfx", bus, ok)
	}
}
