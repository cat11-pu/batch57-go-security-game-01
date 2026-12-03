package task

import (
	"errors"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-09"
)

func newSuppressor(t *testing.T, owners, whitelist []string, maxDepth int) *impl.ImeHotkeySuppressor {
	t.Helper()
	s := impl.NewImeHotkeySuppressor(owners, whitelist, maxDepth)
	if s == nil {
		t.Fatal("NewImeHotkeySuppressor returned nil")
	}
	return s
}

func mustPush(t *testing.T, s *impl.ImeHotkeySuppressor, owner string) {
	t.Helper()
	if err := s.Push(owner); err != nil {
		t.Fatalf("Push(%q) failed: %v", owner, err)
	}
}

func mustDeny(t *testing.T, s *impl.ImeHotkeySuppressor, key string) {
	t.Helper()
	if err := s.Deny(key); err != nil {
		t.Fatalf("Deny(%q) failed: %v", key, err)
	}
}

func statRow(t *testing.T, stats impl.SuppressStats, owner string) impl.OwnerStat {
	t.Helper()
	for _, row := range stats.Owners {
		if row.Owner == owner {
			return row
		}
	}
	t.Fatalf("Stats has no row for owner %q: %+v", owner, stats.Owners)
	return impl.OwnerStat{}
}

func TestConstructionRegistersOwnersAndRejectsUnknown(t *testing.T) {
	s := newSuppressor(t, []string{"chat", "guild"}, []string{"ctrl+s"}, 2)
	if got := s.Depth(); got != 0 {
		t.Fatalf("Depth() on a fresh suppressor = %d, want 0", got)
	}
	suppressing, err := s.Suppressing("chat")
	if err != nil {
		t.Fatalf("Suppressing(chat) on a registered owner failed: %v", err)
	}
	if suppressing {
		t.Fatal("Suppressing(chat) before any push = true, want false")
	}

	if _, err := s.Suppressing("ghost"); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("Suppressing(ghost) error = %v, want ErrOwnerUnknown", err)
	}
	if err := s.Push("ghost"); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("Push(ghost) error = %v, want ErrOwnerUnknown", err)
	}
	if err := s.Pop("ghost"); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("Pop(ghost) error = %v, want ErrOwnerUnknown", err)
	}
	if err := s.Commit("ghost"); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("Commit(ghost) error = %v, want ErrOwnerUnknown", err)
	}
	if _, err := s.Dispatch("ghost", "space"); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("Dispatch(ghost) error = %v, want ErrOwnerUnknown", err)
	}
	if _, err := s.CancelKey("ghost"); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("CancelKey(ghost) error = %v, want ErrOwnerUnknown", err)
	}
	if got := s.Depth(); got != 0 {
		t.Fatalf("Depth() after rejected owner calls = %d, want 0", got)
	}
}

func TestAllowOnlyValidatesFixedWhitelist(t *testing.T) {
	s := newSuppressor(t, []string{"chat"}, []string{"ctrl+s", "alt+enter"}, 2)
	if err := s.Allow("ctrl+s"); err != nil {
		t.Fatalf("Allow(ctrl+s) on a whitelisted key failed: %v", err)
	}
	if err := s.Allow("alt+enter"); err != nil {
		t.Fatalf("Allow(alt+enter) on a whitelisted key failed: %v", err)
	}
	if err := s.Allow("space"); !errors.Is(err, impl.ErrKeyNotAllowed) {
		t.Fatalf("Allow(space) error = %v, want ErrKeyNotAllowed", err)
	}
	if err := s.Allow("space"); !errors.Is(err, impl.ErrKeyNotAllowed) {
		t.Fatalf("repeated Allow(space) error = %v, want ErrKeyNotAllowed because the call must not extend the whitelist", err)
	}

	mustDeny(t, s, "space")
	mustPush(t, s, "chat")
	verdict, err := s.Dispatch("chat", "space")
	if err != nil {
		t.Fatalf("Dispatch(chat, space) failed: %v", err)
	}
	if verdict != impl.VerdictSuppressed {
		t.Fatalf("Dispatch(chat, space) after a refused Allow = %q, want %q", verdict, impl.VerdictSuppressed)
	}
	verdict, err = s.Dispatch("chat", "ctrl+s")
	if err != nil {
		t.Fatalf("Dispatch(chat, ctrl+s) failed: %v", err)
	}
	if verdict != impl.VerdictPass {
		t.Fatalf("Dispatch(chat, ctrl+s) = %q, want %q", verdict, impl.VerdictPass)
	}
}

func TestDenyRegistersActionKeysIdempotently(t *testing.T) {
	s := newSuppressor(t, []string{"chat"}, nil, 3)
	mustPush(t, s, "chat")
	mustDeny(t, s, "space")
	mustDeny(t, s, "space")

	verdict, err := s.Dispatch("chat", "space")
	if err != nil {
		t.Fatalf("Dispatch(chat, space) failed: %v", err)
	}
	if verdict != impl.VerdictSuppressed {
		t.Fatalf("Dispatch of a registered action key = %q, want %q", verdict, impl.VerdictSuppressed)
	}
	verdict, err = s.Dispatch("chat", "a")
	if err != nil {
		t.Fatalf("Dispatch(chat, a) failed: %v", err)
	}
	if verdict != impl.VerdictPass {
		t.Fatalf("Dispatch of an unregistered key = %q, want %q (text keys never trigger actions)", verdict, impl.VerdictPass)
	}

	stats := s.Stats()
	row := statRow(t, stats, "chat")
	if row.Rejected != 1 {
		t.Fatalf("chat rejected receipts after one blocked key = %d, want 1 (repeated Deny must not duplicate the action entry)", row.Rejected)
	}
	if row.Pass != 1 {
		t.Fatalf("chat pass count after one text key = %d, want 1", row.Pass)
	}
}

func TestPushBeyondMaxDepthIsRejected(t *testing.T) {
	s := newSuppressor(t, []string{"chat", "guild"}, nil, 2)
	mustPush(t, s, "chat")
	mustPush(t, s, "chat")
	if err := s.Push("chat"); !errors.Is(err, impl.ErrAlreadySuppressed) {
		t.Fatalf("third Push(chat) at a nesting limit of 2 error = %v, want ErrAlreadySuppressed", err)
	}
	if got := s.Depth(); got != 2 {
		t.Fatalf("Depth() with chat at its limit = %d, want 2", got)
	}
	mustPush(t, s, "guild")
	if err := s.Pop("chat"); err != nil {
		t.Fatalf("Pop(chat) from a full nesting count failed: %v", err)
	}
	mustPush(t, s, "chat")
}

func TestReleaseAtZeroIsUnbalancedAndScopedToOwner(t *testing.T) {
	s := newSuppressor(t, []string{"chat", "guild"}, nil, 3)
	if err := s.Pop("chat"); !errors.Is(err, impl.ErrSuppressionUnbalanced) {
		t.Fatalf("Pop(chat) with no nesting level error = %v, want ErrSuppressionUnbalanced", err)
	}
	mustPush(t, s, "chat")
	mustPush(t, s, "guild")
	if err := s.Pop("guild"); err != nil {
		t.Fatalf("Pop(guild) failed: %v", err)
	}
	if err := s.Pop("guild"); !errors.Is(err, impl.ErrSuppressionUnbalanced) {
		t.Fatalf("second Pop(guild) error = %v, want ErrSuppressionUnbalanced", err)
	}

	suppressing, err := s.Suppressing("chat")
	if err != nil {
		t.Fatalf("Suppressing(chat) failed: %v", err)
	}
	if !suppressing {
		t.Fatal("a release on guild lifted the suppression of chat")
	}
	if got := s.Depth(); got != 1 {
		t.Fatalf("Depth() after guild released its only level = %d, want 1", got)
	}
	if err := s.Pop("chat"); err != nil {
		t.Fatalf("Pop(chat) failed: %v", err)
	}
	if got := s.Depth(); got != 0 {
		t.Fatalf("Depth() after every level was released = %d, want 0", got)
	}
	suppressing, err = s.Suppressing("chat")
	if err != nil {
		t.Fatalf("Suppressing(chat) after release failed: %v", err)
	}
	if suppressing {
		t.Fatal("Suppressing(chat) with a zero nesting count = true, want false")
	}
}

func TestDispatchBlocksActionKeyWhileComposing(t *testing.T) {
	s := newSuppressor(t, []string{"chat"}, []string{"ctrl+s"}, 3)
	mustDeny(t, s, "space")
	mustDeny(t, s, "arrowleft")
	mustPush(t, s, "chat")

	verdict, err := s.Dispatch("chat", "space")
	if err != nil {
		t.Fatalf("Dispatch(chat, space) failed: %v", err)
	}
	if verdict != impl.VerdictSuppressed {
		t.Fatalf("Dispatch(chat, space) while composing = %q, want %q", verdict, impl.VerdictSuppressed)
	}
	verdict, err = s.Dispatch("chat", "arrowleft")
	if err != nil {
		t.Fatalf("Dispatch(chat, arrowleft) failed: %v", err)
	}
	if verdict != impl.VerdictSuppressed {
		t.Fatalf("Dispatch(chat, arrowleft) while composing = %q, want %q", verdict, impl.VerdictSuppressed)
	}
	if got := s.Depth(); got != 1 {
		t.Fatalf("Depth() after blocked keys = %d, want 1 because dispatching never changes the nesting count", got)
	}

	row := statRow(t, s.Stats(), "chat")
	if row.Rejected != 2 {
		t.Fatalf("chat rejected receipts after two blocked keys = %d, want 2", row.Rejected)
	}
	if row.Pass != 0 {
		t.Fatalf("chat pass count while only action keys arrived = %d, want 0", row.Pass)
	}
}

func TestWhitelistedAndTextKeysPassDuringComposition(t *testing.T) {
	s := newSuppressor(t, []string{"chat"}, []string{"ctrl+s", "alt+enter"}, 3)
	mustDeny(t, s, "space")
	mustPush(t, s, "chat")

	for _, key := range []string{"ctrl+s", "alt+enter", "a"} {
		verdict, err := s.Dispatch("chat", key)
		if err != nil {
			t.Fatalf("Dispatch(chat, %q) failed: %v", key, err)
		}
		if verdict != impl.VerdictPass {
			t.Fatalf("Dispatch(chat, %q) while composing = %q, want %q", key, verdict, impl.VerdictPass)
		}
	}
	verdict, err := s.Dispatch("chat", "space")
	if err != nil {
		t.Fatalf("Dispatch(chat, space) failed: %v", err)
	}
	if verdict != impl.VerdictSuppressed {
		t.Fatalf("Dispatch(chat, space) after pass-through keys = %q, want %q", verdict, impl.VerdictSuppressed)
	}
	row := statRow(t, s.Stats(), "chat")
	if row.Pass != 3 {
		t.Fatalf("chat pass count after two whitelisted keys and one text key = %d, want 3", row.Pass)
	}
	if row.Rejected != 1 {
		t.Fatalf("chat rejected receipts after one action key = %d, want 1", row.Rejected)
	}
}

func TestCancelKeyClearsOnlyTheComposition(t *testing.T) {
	s := newSuppressor(t, []string{"chat"}, nil, 3)
	mustDeny(t, s, "escape")
	mustDeny(t, s, "space")

	cancelled, err := s.CancelKey("chat")
	if err != nil {
		t.Fatalf("CancelKey(chat) before composing failed: %v", err)
	}
	if cancelled {
		t.Fatal("CancelKey(chat) with no composition reported a cancellation")
	}

	mustPush(t, s, "chat")
	cancelled, err = s.CancelKey("chat")
	if err != nil {
		t.Fatalf("CancelKey(chat) while composing failed: %v", err)
	}
	if !cancelled {
		t.Fatal("CancelKey(chat) while composing reported no cancellation")
	}
	if got := s.Depth(); got != 0 {
		t.Fatalf("Depth() after cancelling the composition = %d, want 0", got)
	}
	suppressing, err := s.Suppressing("chat")
	if err != nil {
		t.Fatalf("Suppressing(chat) after cancel failed: %v", err)
	}
	if suppressing {
		t.Fatal("Suppressing(chat) after cancel = true, want false")
	}

	verdict, err := s.Dispatch("chat", "escape")
	if err != nil {
		t.Fatalf("Dispatch(chat, escape) after cancel failed: %v", err)
	}
	if verdict != impl.VerdictPass {
		t.Fatalf("Dispatch(chat, escape) after cancel = %q, want %q (the cancel key belongs to the composition only)", verdict, impl.VerdictPass)
	}

	mustPush(t, s, "chat")
	if err := s.Pop("chat"); err != nil {
		t.Fatalf("Pop(chat) after a fresh push failed: %v", err)
	}
	row := statRow(t, s.Stats(), "chat")
	if row.Cancelled != 1 {
		t.Fatalf("chat cancel count = %d, want 1", row.Cancelled)
	}
	if row.Rejected != 0 {
		t.Fatalf("chat rejected receipts after cancel = %d, want 0", row.Rejected)
	}
}

func TestCommitZeroesCountAndBlocksSameFramePush(t *testing.T) {
	s := newSuppressor(t, []string{"chat", "guild"}, nil, 3)
	if err := s.AdvanceFrame(7); err != nil {
		t.Fatalf("AdvanceFrame(7) failed: %v", err)
	}
	mustPush(t, s, "chat")
	mustPush(t, s, "chat")
	if err := s.Commit("chat"); err != nil {
		t.Fatalf("Commit(chat) failed: %v", err)
	}
	if got := s.Depth(); got != 0 {
		t.Fatalf("Depth() after Commit(chat) = %d, want 0", got)
	}
	suppressing, err := s.Suppressing("chat")
	if err != nil {
		t.Fatalf("Suppressing(chat) after commit failed: %v", err)
	}
	if suppressing {
		t.Fatal("Suppressing(chat) after commit = true, want false")
	}
	if err := s.Push("chat"); !errors.Is(err, impl.ErrAlreadySuppressed) {
		t.Fatalf("Push(chat) in the committed frame error = %v, want ErrAlreadySuppressed", err)
	}
	mustPush(t, s, "guild")
	if err := s.AdvanceFrame(8); err != nil {
		t.Fatalf("AdvanceFrame(8) failed: %v", err)
	}
	mustPush(t, s, "chat")
}

func TestAdvanceFrameIgnoresNonIncreasingTicks(t *testing.T) {
	s := newSuppressor(t, []string{"chat"}, nil, 3)
	if err := s.AdvanceFrame(10); err != nil {
		t.Fatalf("AdvanceFrame(10) failed: %v", err)
	}
	mustPush(t, s, "chat")
	if err := s.Commit("chat"); err != nil {
		t.Fatalf("Commit(chat) failed: %v", err)
	}
	if err := s.Push("chat"); !errors.Is(err, impl.ErrAlreadySuppressed) {
		t.Fatalf("Push(chat) right after commit error = %v, want ErrAlreadySuppressed", err)
	}

	if err := s.AdvanceFrame(10); err != nil {
		t.Fatalf("AdvanceFrame with the same frame failed: %v", err)
	}
	if err := s.Push("chat"); !errors.Is(err, impl.ErrAlreadySuppressed) {
		t.Fatalf("Push(chat) after a repeated frame error = %v, want the commit mark to survive", err)
	}
	if err := s.AdvanceFrame(9); err != nil {
		t.Fatalf("AdvanceFrame with an earlier frame failed: %v", err)
	}
	if err := s.Push("chat"); !errors.Is(err, impl.ErrAlreadySuppressed) {
		t.Fatalf("Push(chat) after a backwards frame error = %v, want the commit mark to survive", err)
	}

	if err := s.AdvanceFrame(11); err != nil {
		t.Fatalf("AdvanceFrame(11) failed: %v", err)
	}
	mustPush(t, s, "chat")
}

func TestDepthSumsEveryOwner(t *testing.T) {
	s := newSuppressor(t, []string{"chat", "guild"}, nil, 3)
	mustPush(t, s, "chat")
	mustPush(t, s, "guild")
	if got := s.Depth(); got != 2 {
		t.Fatalf("Depth() with one level on each owner = %d, want 2", got)
	}
	for _, owner := range []string{"chat", "guild"} {
		suppressing, err := s.Suppressing(owner)
		if err != nil {
			t.Fatalf("Suppressing(%q) failed: %v", owner, err)
		}
		if !suppressing {
			t.Fatalf("Suppressing(%q) with one level = false, want true", owner)
		}
	}
	if err := s.Pop("chat"); err != nil {
		t.Fatalf("Pop(chat) failed: %v", err)
	}
	if got := s.Depth(); got != 1 {
		t.Fatalf("Depth() after popping chat = %d, want 1", got)
	}
	suppressing, err := s.Suppressing("chat")
	if err != nil {
		t.Fatalf("Suppressing(chat) after pop failed: %v", err)
	}
	if suppressing {
		t.Fatal("Suppressing(chat) after its only level was released = true, want false")
	}
	suppressing, err = s.Suppressing("guild")
	if err != nil {
		t.Fatalf("Suppressing(guild) failed: %v", err)
	}
	if !suppressing {
		t.Fatal("Suppressing(guild) = false while guild still holds its level")
	}
	if err := s.Pop("guild"); err != nil {
		t.Fatalf("Pop(guild) failed: %v", err)
	}
	if got := s.Depth(); got != 0 {
		t.Fatalf("Depth() after every level was released = %d, want 0", got)
	}
}

func TestSnapshotRestoreKeepsMaskReceiptsAndFrame(t *testing.T) {
	owners := []string{"chat", "guild"}
	whitelist := []string{"ctrl+s"}
	s := newSuppressor(t, owners, whitelist, 3)
	mustDeny(t, s, "space")
	if err := s.AdvanceFrame(5); err != nil {
		t.Fatalf("AdvanceFrame(5) failed: %v", err)
	}
	mustPush(t, s, "chat")
	verdict, err := s.Dispatch("chat", "space")
	if err != nil {
		t.Fatalf("Dispatch(chat, space) failed: %v", err)
	}
	if verdict != impl.VerdictSuppressed {
		t.Fatalf("Dispatch(chat, space) while composing = %q, want %q", verdict, impl.VerdictSuppressed)
	}
	mustPush(t, s, "guild")
	if err := s.Commit("guild"); err != nil {
		t.Fatalf("Commit(guild) failed: %v", err)
	}

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := s.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed bytes error = %v, want ErrInvalidSnapshot", err)
	}
	if got := s.Depth(); got != 1 {
		t.Fatalf("Depth() after a rejected Restore = %d, want the live depth 1", got)
	}
	suppressing, err := s.Suppressing("chat")
	if err != nil {
		t.Fatalf("Suppressing(chat) after a rejected Restore failed: %v", err)
	}
	if !suppressing {
		t.Fatal("a rejected Restore lifted the live suppression")
	}

	restored := newSuppressor(t, owners, whitelist, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Depth(); got != 1 {
		t.Fatalf("Depth() after Restore = %d, want 1", got)
	}
	suppressing, err = restored.Suppressing("chat")
	if err != nil {
		t.Fatalf("Suppressing(chat) after Restore failed: %v", err)
	}
	if !suppressing {
		t.Fatal("Suppressing(chat) after Restore = false, want true")
	}
	row := statRow(t, restored.Stats(), "chat")
	if row.Rejected != 1 {
		t.Fatalf("chat rejected receipts after Restore = %d, want 1", row.Rejected)
	}
	verdict, err = restored.Dispatch("chat", "space")
	if err != nil {
		t.Fatalf("Dispatch(chat, space) after Restore failed: %v", err)
	}
	if verdict != impl.VerdictSuppressed {
		t.Fatalf("Dispatch(chat, space) after Restore = %q, want %q because the action key set is restored too", verdict, impl.VerdictSuppressed)
	}
	if err := restored.Allow("ctrl+s"); err != nil {
		t.Fatalf("Allow(ctrl+s) after Restore failed: %v", err)
	}
	if err := restored.Allow("ctrl+x"); !errors.Is(err, impl.ErrKeyNotAllowed) {
		t.Fatalf("Allow(ctrl+x) after Restore error = %v, want the restored whitelist to stay fixed", err)
	}

	if err := restored.Push("guild"); !errors.Is(err, impl.ErrAlreadySuppressed) {
		t.Fatalf("Push(guild) after Restore error = %v, want the restored commit mark of frame 5 to block it", err)
	}
	if err := restored.AdvanceFrame(4); err != nil {
		t.Fatalf("AdvanceFrame(4) after Restore failed: %v", err)
	}
	if err := restored.Push("guild"); !errors.Is(err, impl.ErrAlreadySuppressed) {
		t.Fatalf("Push(guild) after a backwards frame error = %v, want the restored commit mark to survive", err)
	}
	if err := restored.AdvanceFrame(6); err != nil {
		t.Fatalf("AdvanceFrame(6) after Restore failed: %v", err)
	}
	mustPush(t, restored, "guild")
	if got := restored.Depth(); got != 2 {
		t.Fatalf("Depth() after the restored guard reopened guild = %d, want 2", got)
	}
}

func TestRestoreRejectsStructuralMismatch(t *testing.T) {
	s := newSuppressor(t, []string{"chat"}, []string{"ctrl+s"}, 2)
	mustDeny(t, s, "space")
	mustPush(t, s, "chat")
	verdict, err := s.Dispatch("chat", "space")
	if err != nil {
		t.Fatalf("Dispatch(chat, space) failed: %v", err)
	}
	if verdict != impl.VerdictSuppressed {
		t.Fatalf("Dispatch(chat, space) while composing = %q, want %q", verdict, impl.VerdictSuppressed)
	}

	bad := []struct {
		label   string
		payload string
	}{
		{"empty bytes", ""},
		{"truncated json", `{"version":1,"frame":0,"owners":[`},
		{"json null", "null"},
		{"wrong version", `{"version":2,"frame":0,"owners":[{"owner":"chat","depth":1}],"whitelist":[],"actions":[]}`},
		{"unknown owner", `{"version":1,"frame":0,"owners":[{"owner":"ghost","depth":0}],"whitelist":[],"actions":[]}`},
		{"depth above limit", `{"version":1,"frame":0,"owners":[{"owner":"chat","depth":3}],"whitelist":[],"actions":[]}`},
		{"committed with depth", `{"version":1,"frame":0,"owners":[{"owner":"chat","depth":1,"committed":true}],"whitelist":[],"actions":[]}`},
		{"negative counter", `{"version":1,"frame":0,"owners":[{"owner":"chat","depth":0,"pass":-1}],"whitelist":[],"actions":[]}`},
	}
	for _, tc := range bad {
		if err := s.Restore([]byte(tc.payload)); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore with %s error = %v, want ErrInvalidSnapshot", tc.label, err)
		}
		if got := s.Depth(); got != 1 {
			t.Fatalf("Depth() after a rejected Restore with %s = %d, want the live depth 1", tc.label, got)
		}
		suppressing, err := s.Suppressing("chat")
		if err != nil {
			t.Fatalf("Suppressing(chat) after a rejected Restore with %s failed: %v", tc.label, err)
		}
		if !suppressing {
			t.Fatalf("a rejected Restore with %s lifted the live suppression", tc.label)
		}
		if err := s.Allow("ctrl+s"); err != nil {
			t.Fatalf("Allow(ctrl+s) after a rejected Restore with %s failed: %v", tc.label, err)
		}
		row := statRow(t, s.Stats(), "chat")
		if row.Rejected != 1 {
			t.Fatalf("chat rejected receipts after a rejected Restore with %s = %d, want 1", tc.label, row.Rejected)
		}
	}
}

func TestStatsFollowOwnerOrderAndRepeat(t *testing.T) {
	run := func(t *testing.T) impl.SuppressStats {
		t.Helper()
		s := newSuppressor(t, []string{"chat", "guild"}, []string{"ctrl+s"}, 3)
		mustDeny(t, s, "space")
		mustPush(t, s, "chat")
		mustPush(t, s, "guild")
		if _, err := s.Dispatch("chat", "space"); err != nil {
			t.Fatalf("Dispatch(chat, space) failed: %v", err)
		}
		if _, err := s.Dispatch("chat", "a"); err != nil {
			t.Fatalf("Dispatch(chat, a) failed: %v", err)
		}
		if _, err := s.Dispatch("guild", "ctrl+s"); err != nil {
			t.Fatalf("Dispatch(guild, ctrl+s) failed: %v", err)
		}
		cancelled, err := s.CancelKey("guild")
		if err != nil {
			t.Fatalf("CancelKey(guild) failed: %v", err)
		}
		if !cancelled {
			t.Fatal("CancelKey(guild) while composing reported no cancellation")
		}
		if _, err := s.Dispatch("chat", "b"); err != nil {
			t.Fatalf("Dispatch(chat, b) failed: %v", err)
		}
		return s.Stats()
	}

	first := run(t)
	second := run(t)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("Stats after the same input sequence differ:\nfirst  = %+v\nsecond = %+v", first, second)
	}
	stats := first
	if len(stats.Owners) != 2 {
		t.Fatalf("Stats rows = %d, want 2", len(stats.Owners))
	}
	if stats.Owners[0].Owner != "chat" || stats.Owners[1].Owner != "guild" {
		t.Fatalf("Stats owner order = [%q %q], want [chat guild]", stats.Owners[0].Owner, stats.Owners[1].Owner)
	}
	chat := stats.Owners[0]
	if chat.Pass != 2 || chat.Rejected != 1 || chat.Cancelled != 0 {
		t.Fatalf("chat row = %+v, want pass 2, rejected 1, cancelled 0", chat)
	}
	guild := stats.Owners[1]
	if guild.Pass != 1 || guild.Rejected != 0 || guild.Cancelled != 1 {
		t.Fatalf("guild row = %+v, want pass 1, rejected 0, cancelled 1", guild)
	}
	if stats.Depth != 1 {
		t.Fatalf("Stats depth = %d, want 1 because only chat keeps a level", stats.Depth)
	}
	if stats.Frame != 0 {
		t.Fatalf("Stats frame = %d, want 0 because no frame was advanced", stats.Frame)
	}
}

func TestConcurrentReadersNeverSeeTornDepth(t *testing.T) {
	s := newSuppressor(t, []string{"chat"}, nil, 4)
	mustDeny(t, s, "space")

	const readers = 8
	const loops = 120
	start := make(chan struct{})
	depths := make(chan int, readers*loops)
	readErrs := make(chan error, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
		readLoop:
			for j := 0; j < loops; j++ {
				depths <- s.Depth()
				if _, err := s.Suppressing("chat"); err != nil {
					select {
					case readErrs <- err:
					default:
					}
					break readLoop
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)

	var writerErr error
	for k := 0; k < 60; k++ {
		if err := s.Push("chat"); err != nil {
			writerErr = err
			break
		}
		if err := s.Pop("chat"); err != nil {
			writerErr = err
			break
		}
	}
	wg.Wait()
	close(depths)
	close(readErrs)

	if writerErr != nil {
		t.Fatalf("pushing and releasing alternately failed: %v", writerErr)
	}
	for err := range readErrs {
		t.Fatalf("concurrent Suppressing(chat) failed: %v", err)
	}
	seen := 0
	for depth := range depths {
		seen++
		if depth != 0 && depth != 1 {
			t.Fatalf("a reader observed depth %d while one level was toggled, want 0 or 1", depth)
		}
	}
	if seen != readers*loops {
		t.Fatalf("readers observed %d depths, want %d", seen, readers*loops)
	}
	if got := s.Depth(); got != 0 {
		t.Fatalf("Depth() after every push was paired with a pop = %d, want 0", got)
	}
}
