package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-02"
)

func newRouter(t *testing.T) *impl.LocalePlaceholderRouter {
	t.Helper()
	r := &impl.LocalePlaceholderRouter{}
	if r == nil {
		t.Fatal("LocalePlaceholderRouter zero value is not usable")
	}
	return r
}

func mustRegister(t *testing.T, r *impl.LocalePlaceholderRouter, tag, key, template string) {
	t.Helper()
	if err := r.Register(tag, key, template); err != nil {
		t.Fatalf("Register(%q, %q) failed: %v", tag, key, err)
	}
}

func mustCompile(t *testing.T, r *impl.LocalePlaceholderRouter, tag, key string) {
	t.Helper()
	if err := r.Compile(tag, key); err != nil {
		t.Fatalf("Compile(%q, %q) failed: %v", tag, key, err)
	}
}

func mustRender(t *testing.T, r *impl.LocalePlaceholderRouter, tag, key string, args map[string]string) string {
	t.Helper()
	out, err := r.Render(tag, key, args)
	if err != nil {
		t.Fatalf("Render(%q, %q) failed: %v", tag, key, err)
	}
	return out
}

func mustPlaceholders(t *testing.T, r *impl.LocalePlaceholderRouter, tag, key string) []string {
	t.Helper()
	names, err := r.Placeholders(tag, key)
	if err != nil {
		t.Fatalf("Placeholders(%q, %q) failed: %v", tag, key, err)
	}
	return names
}

func TestRegisterValidatesTemplate(t *testing.T) {
	r := newRouter(t)
	if err := r.Register("zh-Hans", "empty", ""); !errors.Is(err, impl.ErrTemplateInvalid) {
		t.Fatalf("Register with an empty template error = %v, want ErrTemplateInvalid", err)
	}
	if err := r.Register("zh-Hans", "open", "{player 获得 {gold}"); !errors.Is(err, impl.ErrUnbalancedBrace) {
		t.Fatalf("Register with an unclosed placeholder error = %v, want ErrUnbalancedBrace", err)
	}
	if err := r.Register("zh-Hans", "close", "{player} 获得 gold}"); !errors.Is(err, impl.ErrUnbalancedBrace) {
		t.Fatalf("Register with a stray closing brace error = %v, want ErrUnbalancedBrace", err)
	}
	if keys := r.Keys("zh-Hans"); len(keys) != 0 {
		t.Fatalf("Keys after rejected registrations = %v, want no entries", keys)
	}

	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold} 金币")
	if keys := r.Keys("zh-Hans"); !slices.Equal(keys, []string{"reward.gold"}) {
		t.Fatalf("Keys after a valid registration = %v, want [reward.gold]", keys)
	}
}

func TestRegisterOverwritesAndResetsCompiledState(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold}")
	mustCompile(t, r, "zh-Hans", "reward.gold")
	if names := mustPlaceholders(t, r, "zh-Hans", "reward.gold"); !slices.Equal(names, []string{"player", "gold"}) {
		t.Fatalf("Placeholders = %v, want [player gold]", names)
	}
	if out := mustRender(t, r, "zh-Hans", "reward.gold", map[string]string{"player": "小明", "gold": "1200"}); out != "小明 获得 1200" {
		t.Fatalf("Render = %q, want %q", out, "小明 获得 1200")
	}

	mustRegister(t, r, "zh-Hans", "reward.gold", "{gold} 金币归 {player}")
	if _, err := r.Render("zh-Hans", "reward.gold", map[string]string{"player": "小明", "gold": "1200"}); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Render right after re-registration error = %v, want ErrKeyMissing", err)
	}
	if _, err := r.Placeholders("zh-Hans", "reward.gold"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Placeholders right after re-registration error = %v, want ErrKeyMissing", err)
	}

	mustCompile(t, r, "zh-Hans", "reward.gold")
	if names := mustPlaceholders(t, r, "zh-Hans", "reward.gold"); !slices.Equal(names, []string{"gold", "player"}) {
		t.Fatalf("Placeholders after recompiling = %v, want [gold player]", names)
	}
	if out := mustRender(t, r, "zh-Hans", "reward.gold", map[string]string{"player": "小明", "gold": "1200"}); out != "1200 金币归 小明" {
		t.Fatalf("Render after recompiling = %q, want %q", out, "1200 金币归 小明")
	}
	if keys := r.Keys("zh-Hans"); !slices.Equal(keys, []string{"reward.gold"}) {
		t.Fatalf("Keys after overwriting = %v, want one entry", keys)
	}
}

func TestCompileRequiresRegisteredKeyAndIsRepeatable(t *testing.T) {
	r := newRouter(t)
	if err := r.Compile("zh-Hans", "missing"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Compile of an unknown entry error = %v, want ErrKeyMissing", err)
	}
	if err := r.Compile("zh-Hans", "missing"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("repeated Compile of an unknown entry error = %v, want ErrKeyMissing", err)
	}

	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold} 金币")
	mustCompile(t, r, "zh-Hans", "reward.gold")
	first := mustPlaceholders(t, r, "zh-Hans", "reward.gold")
	mustCompile(t, r, "zh-Hans", "reward.gold")
	second := mustPlaceholders(t, r, "zh-Hans", "reward.gold")
	if !slices.Equal(first, []string{"player", "gold"}) || !slices.Equal(second, first) {
		t.Fatalf("Placeholders across repeated Compile = %v then %v, want the same [player gold]", first, second)
	}
	if out := mustRender(t, r, "zh-Hans", "reward.gold", map[string]string{"player": "阿岚", "gold": "90"}); out != "阿岚 获得 90 金币" {
		t.Fatalf("Render = %q, want %q", out, "阿岚 获得 90 金币")
	}
}

func TestRenderBindsByNameRegardlessOfWordOrder(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold} 金币")
	mustRegister(t, r, "zh-Hant", "reward.gold", "{gold} 枚金币由 {player} 获得")
	mustCompile(t, r, "zh-Hans", "reward.gold")
	mustCompile(t, r, "zh-Hant", "reward.gold")

	args := map[string]string{"player": "阿岚", "gold": "1200"}
	if out := mustRender(t, r, "zh-Hans", "reward.gold", args); out != "阿岚 获得 1200 金币" {
		t.Fatalf("Render(zh-Hans) = %q, want %q", out, "阿岚 获得 1200 金币")
	}
	if out := mustRender(t, r, "zh-Hant", "reward.gold", args); out != "1200 枚金币由 阿岚 获得" {
		t.Fatalf("Render(zh-Hant) = %q, want %q", out, "1200 枚金币由 阿岚 获得")
	}
	if out := mustRender(t, r, "zh-Hans", "reward.gold", args); out != "阿岚 获得 1200 金币" {
		t.Fatalf("repeated Render(zh-Hans) = %q, want the stable %q", out, "阿岚 获得 1200 金币")
	}
}

func TestRenderRejectsMissingAndExtraArgs(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold} 金币")
	mustCompile(t, r, "zh-Hans", "reward.gold")

	out, err := r.Render("zh-Hans", "reward.gold", map[string]string{"player": "阿岚"})
	if !errors.Is(err, impl.ErrArgMissing) {
		t.Fatalf("Render without gold error = %v, want ErrArgMissing", err)
	}
	if out != "" {
		t.Fatalf("Render without gold produced %q, want no text at all", out)
	}
	out, err = r.Render("zh-Hans", "reward.gold", map[string]string{"player": "阿岚", "gold": "1200", "bonus": "5"})
	if !errors.Is(err, impl.ErrArgExtra) {
		t.Fatalf("Render with an extra name error = %v, want ErrArgExtra", err)
	}
	if out != "" {
		t.Fatalf("Render with an extra name produced %q, want no text at all", out)
	}
	if stats := r.Stats(); stats.Renders != 0 {
		t.Fatalf("Stats.Renders after rejected renders = %d, want 0", stats.Renders)
	}
}

func TestPlaceholdersKeepsFirstAppearanceOrder(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "quest.reward", "{zeta} 先把 {alpha} 交给 {mid}")
	mustCompile(t, r, "zh-Hans", "quest.reward")
	names := mustPlaceholders(t, r, "zh-Hans", "quest.reward")
	if !slices.Equal(names, []string{"zeta", "alpha", "mid"}) {
		t.Fatalf("Placeholders = %v, want first-appearance order [zeta alpha mid]", names)
	}
	again := mustPlaceholders(t, r, "zh-Hans", "quest.reward")
	if !slices.Equal(again, names) {
		t.Fatalf("repeated Placeholders = %v, want the stable %v", again, names)
	}
}

func TestMissingAndExtraQueriesAreSortedAndReadOnly(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "quest.reward", "{alpha} 与 {mid} 与 {zeta}")
	mustCompile(t, r, "zh-Hans", "quest.reward")

	args := map[string]string{"zeta": "1", "extra_b": "2", "extra_a": "3"}
	missing, err := r.MissingArgs("zh-Hans", "quest.reward", args)
	if err != nil {
		t.Fatalf("MissingArgs failed: %v", err)
	}
	if !slices.Equal(missing, []string{"alpha", "mid"}) {
		t.Fatalf("MissingArgs = %v, want ascending [alpha mid]", missing)
	}
	extra, err := r.ExtraArgs("zh-Hans", "quest.reward", args)
	if err != nil {
		t.Fatalf("ExtraArgs failed: %v", err)
	}
	if !slices.Equal(extra, []string{"extra_a", "extra_b"}) {
		t.Fatalf("ExtraArgs = %v, want ascending [extra_a extra_b]", extra)
	}
	if _, err := r.Render("zh-Hans", "quest.reward", args); !errors.Is(err, impl.ErrArgMissing) {
		t.Fatalf("Render with missing and extra names error = %v, want ErrArgMissing", err)
	}

	exact := map[string]string{"alpha": "甲", "mid": "乙", "zeta": "丙"}
	missing, err = r.MissingArgs("zh-Hans", "quest.reward", exact)
	if err != nil || len(missing) != 0 {
		t.Fatalf("MissingArgs for an exact set = %v, %v, want empty", missing, err)
	}
	extra, err = r.ExtraArgs("zh-Hans", "quest.reward", exact)
	if err != nil || len(extra) != 0 {
		t.Fatalf("ExtraArgs for an exact set = %v, %v, want empty", extra, err)
	}
	if out := mustRender(t, r, "zh-Hans", "quest.reward", exact); out != "甲 与 乙 与 丙" {
		t.Fatalf("Render with an exact set = %q, want %q", out, "甲 与 乙 与 丙")
	}
	if out := mustRender(t, r, "zh-Hans", "quest.reward", exact); out != "甲 与 乙 与 丙" {
		t.Fatalf("repeated Render = %q, want the stable %q", out, "甲 与 乙 与 丙")
	}
}

func TestRenderAndQueriesRequireCompile(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold} 金币")
	args := map[string]string{"player": "阿岚", "gold": "1200"}

	if out, err := r.Render("zh-Hans", "reward.gold", args); !errors.Is(err, impl.ErrKeyMissing) || out != "" {
		t.Fatalf("Render before Compile = %q, %v, want empty text and ErrKeyMissing", out, err)
	}
	if _, err := r.Placeholders("zh-Hans", "reward.gold"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Placeholders before Compile error = %v, want ErrKeyMissing", err)
	}
	if _, err := r.MissingArgs("zh-Hans", "reward.gold", args); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("MissingArgs before Compile error = %v, want ErrKeyMissing", err)
	}
	if _, err := r.ExtraArgs("zh-Hans", "reward.gold", args); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("ExtraArgs before Compile error = %v, want ErrKeyMissing", err)
	}

	mustCompile(t, r, "zh-Hans", "reward.gold")
	if out := mustRender(t, r, "zh-Hans", "reward.gold", args); out != "阿岚 获得 1200 金币" {
		t.Fatalf("Render after Compile = %q, want %q", out, "阿岚 获得 1200 金币")
	}
}

func TestCompileRejectsPositionalAndMalformedNames(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "positional", "{0} 获得 {gold}")
	if err := r.Compile("zh-Hans", "positional"); !errors.Is(err, impl.ErrPlaceholderUnknown) {
		t.Fatalf("Compile of a positional placeholder error = %v, want ErrPlaceholderUnknown", err)
	}
	if _, err := r.Placeholders("zh-Hans", "positional"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Placeholders after a failed Compile error = %v, want ErrKeyMissing", err)
	}
	if _, err := r.Render("zh-Hans", "positional", map[string]string{"0": "甲", "gold": "1"}); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Render after a failed Compile error = %v, want ErrKeyMissing", err)
	}

	mustRegister(t, r, "zh-Hans", "blank.name", "{}")
	if err := r.Compile("zh-Hans", "blank.name"); !errors.Is(err, impl.ErrTemplateInvalid) {
		t.Fatalf("Compile of an empty placeholder name error = %v, want ErrTemplateInvalid", err)
	}
	mustRegister(t, r, "zh-Hans", "spaced.name", "{bad name}")
	if err := r.Compile("zh-Hans", "spaced.name"); !errors.Is(err, impl.ErrTemplateInvalid) {
		t.Fatalf("Compile of a malformed placeholder name error = %v, want ErrTemplateInvalid", err)
	}
	if _, err := r.Placeholders("zh-Hans", "blank.name"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Placeholders for the empty-name entry error = %v, want ErrKeyMissing", err)
	}
}

func TestNumberFormattingPerLanguage(t *testing.T) {
	r := newRouter(t)
	if err := r.SetNumberFormat("de-DE", ",", "."); err != nil {
		t.Fatalf("SetNumberFormat(de-DE) failed: %v", err)
	}
	mustRegister(t, r, "de-DE", "reward.gold", "{player} 获得 {gold} 金币")
	mustCompile(t, r, "de-DE", "reward.gold")

	cases := []struct {
		gold string
		want string
	}{
		{"1234567", "1.234.567"},
		{"1234.5", "1.234,5"},
		{"-9876", "-9.876"},
		{"42", "42"},
		{"abc", "abc"},
	}
	for _, tc := range cases {
		out := mustRender(t, r, "de-DE", "reward.gold", map[string]string{"player": "艾玛", "gold": tc.gold})
		want := "艾玛 获得 " + tc.want + " 金币"
		if out != want {
			t.Fatalf("Render with gold %q = %q, want %q", tc.gold, out, want)
		}
	}

	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold} 金币")
	mustCompile(t, r, "zh-Hans", "reward.gold")
	if out := mustRender(t, r, "zh-Hans", "reward.gold", map[string]string{"player": "艾玛", "gold": "1234567"}); out != "艾玛 获得 1234567 金币" {
		t.Fatalf("Render without a language format = %q, want the raw value", out)
	}
}

func TestSetNumberFormatValidatesSeparators(t *testing.T) {
	r := newRouter(t)
	bad := [][2]string{
		{"", "."},
		{",", ""},
		{",", ","},
		{"..", "."},
	}
	for _, pair := range bad {
		if err := r.SetNumberFormat("de-DE", pair[0], pair[1]); !errors.Is(err, impl.ErrNumberFormat) {
			t.Fatalf("SetNumberFormat(%q, %q) error = %v, want ErrNumberFormat", pair[0], pair[1], err)
		}
	}
	mustRegister(t, r, "de-DE", "reward.gold", "{player} 获得 {gold} 金币")
	mustCompile(t, r, "de-DE", "reward.gold")
	if out := mustRender(t, r, "de-DE", "reward.gold", map[string]string{"player": "艾玛", "gold": "1234.5"}); out != "艾玛 获得 1234.5 金币" {
		t.Fatalf("Render after rejected formats = %q, want the raw value", out)
	}

	if err := r.SetNumberFormat("de-DE", ",", "."); err != nil {
		t.Fatalf("SetNumberFormat(de-DE) failed: %v", err)
	}
	if out := mustRender(t, r, "de-DE", "reward.gold", map[string]string{"player": "艾玛", "gold": "1234.5"}); out != "艾玛 获得 1.234,5 金币" {
		t.Fatalf("Render after a valid format = %q, want %q", out, "艾玛 获得 1.234,5 金币")
	}
	if err := r.SetNumberFormat("de-DE", ".", "."); !errors.Is(err, impl.ErrNumberFormat) {
		t.Fatalf("SetNumberFormat with equal separators error = %v, want ErrNumberFormat", err)
	}
	if out := mustRender(t, r, "de-DE", "reward.gold", map[string]string{"player": "艾玛", "gold": "1234.5"}); out != "艾玛 获得 1.234,5 金币" {
		t.Fatalf("Render after a rejected change = %q, want the kept %q", out, "艾玛 获得 1.234,5 金币")
	}
}

func TestUnregisterRemovesKeyAndLanguage(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold}")
	mustRegister(t, r, "zh-Hans", "dialog.close", "关闭")
	mustRegister(t, r, "en-US", "menu.start", "Start")
	mustCompile(t, r, "zh-Hans", "reward.gold")
	mustCompile(t, r, "en-US", "menu.start")

	if keys := r.Keys("zh-Hans"); !slices.Equal(keys, []string{"dialog.close", "reward.gold"}) {
		t.Fatalf("Keys(zh-Hans) = %v, want ascending [dialog.close reward.gold]", keys)
	}
	r.Unregister("zh-Hans", "reward.gold")
	if keys := r.Keys("zh-Hans"); !slices.Equal(keys, []string{"dialog.close"}) {
		t.Fatalf("Keys after Unregister = %v, want [dialog.close]", keys)
	}
	if _, err := r.Render("zh-Hans", "reward.gold", map[string]string{"player": "阿岚", "gold": "1"}); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Render of the removed entry error = %v, want ErrKeyMissing", err)
	}
	if _, err := r.Placeholders("zh-Hans", "reward.gold"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Placeholders of the removed entry error = %v, want ErrKeyMissing", err)
	}

	r.Unregister("zh-Hans", "absent")
	if keys := r.Keys("zh-Hans"); !slices.Equal(keys, []string{"dialog.close"}) {
		t.Fatalf("Keys after Unregister of an unknown key = %v, want the untouched [dialog.close]", keys)
	}

	r.Unregister("zh-Hans", "")
	if keys := r.Keys("zh-Hans"); len(keys) != 0 {
		t.Fatalf("Keys after Unregister of the language = %v, want no entries", keys)
	}
	if _, err := r.Render("zh-Hans", "dialog.close", nil); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Render after the language was removed error = %v, want ErrKeyMissing", err)
	}
	if out := mustRender(t, r, "en-US", "menu.start", nil); out != "Start" {
		t.Fatalf("Render of the other language = %q, want Start", out)
	}
	if stats := r.Stats(); stats.Tags != 1 || stats.Entries != 1 {
		t.Fatalf("Stats after Unregister = %+v, want one language and one entry", stats)
	}
}

func TestStatsCountsSuccessfulRendersOnly(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold}")
	mustRegister(t, r, "zh-Hans", "dialog.close", "关闭")
	mustCompile(t, r, "zh-Hans", "reward.gold")
	mustCompile(t, r, "zh-Hans", "dialog.close")

	if stats := r.Stats(); stats.Tags != 1 || stats.Entries != 2 || stats.Compiled != 2 || stats.Renders != 0 {
		t.Fatalf("Stats after registration = %+v, want 1/2/2/0", stats)
	}
	args := map[string]string{"player": "阿岚", "gold": "1200"}
	mustRender(t, r, "zh-Hans", "reward.gold", args)
	mustRender(t, r, "zh-Hans", "reward.gold", args)
	mustRender(t, r, "zh-Hans", "dialog.close", nil)
	if stats := r.Stats(); stats.Renders != 3 {
		t.Fatalf("Stats.Renders after three renders = %d, want 3", stats.Renders)
	}

	if _, err := r.Render("zh-Hans", "reward.gold", map[string]string{"player": "阿岚"}); !errors.Is(err, impl.ErrArgMissing) {
		t.Fatalf("Render without gold error = %v, want ErrArgMissing", err)
	}
	if _, err := r.Render("zh-Hans", "reward.gold", map[string]string{"player": "阿岚", "gold": "1", "bonus": "2"}); !errors.Is(err, impl.ErrArgExtra) {
		t.Fatalf("Render with an extra name error = %v, want ErrArgExtra", err)
	}
	mustCompile(t, r, "zh-Hans", "reward.gold")
	if stats := r.Stats(); stats.Renders != 3 || stats.Compiled != 2 {
		t.Fatalf("Stats after rejected renders and recompiling = %+v, want Renders 3 and Compiled 2", stats)
	}

	mustRegister(t, r, "zh-Hans", "quest.title", "任务")
	mustRegister(t, r, "en-US", "menu.start", "Start")
	if stats := r.Stats(); stats.Tags != 2 || stats.Entries != 4 || stats.Compiled != 2 {
		t.Fatalf("Stats after new registrations = %+v, want Tags 2, Entries 4, Compiled 2", stats)
	}
}

func TestSnapshotRestorePreservesDeclarations(t *testing.T) {
	r := newRouter(t)
	if err := r.SetNumberFormat("de-DE", ",", "."); err != nil {
		t.Fatalf("SetNumberFormat(de-DE) failed: %v", err)
	}
	mustRegister(t, r, "de-DE", "reward.gold", "{player} 获得 {gold} 金币")
	mustCompile(t, r, "de-DE", "reward.gold")
	mustRegister(t, r, "de-DE", "menu.title", "开始游戏")
	args := map[string]string{"player": "艾玛", "gold": "1200"}
	mustRender(t, r, "de-DE", "reward.gold", args)
	mustRender(t, r, "de-DE", "reward.gold", args)

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := r.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of broken data error = %v, want ErrInvalidSnapshot", err)
	}
	if names := mustPlaceholders(t, r, "de-DE", "reward.gold"); !slices.Equal(names, []string{"player", "gold"}) {
		t.Fatalf("Placeholders after a rejected Restore = %v, want [player gold]", names)
	}
	if stats := r.Stats(); stats.Renders != 2 {
		t.Fatalf("Stats.Renders after a rejected Restore = %d, want 2", stats.Renders)
	}

	restored := newRouter(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Tags != 1 || stats.Entries != 2 || stats.Compiled != 1 || stats.Renders != 2 {
		t.Fatalf("Stats after Restore = %+v, want 1/2/1/2", stats)
	}
	if keys := restored.Keys("de-DE"); !slices.Equal(keys, []string{"menu.title", "reward.gold"}) {
		t.Fatalf("Keys after Restore = %v, want [menu.title reward.gold]", keys)
	}
	if names := mustPlaceholders(t, restored, "de-DE", "reward.gold"); !slices.Equal(names, []string{"player", "gold"}) {
		t.Fatalf("Placeholders after Restore = %v, want [player gold]", names)
	}
	if out := mustRender(t, restored, "de-DE", "reward.gold", map[string]string{"player": "艾玛", "gold": "1234.5"}); out != "艾玛 获得 1.234,5 金币" {
		t.Fatalf("Render after Restore = %q, want %q", out, "艾玛 获得 1.234,5 金币")
	}
	if _, err := restored.Render("de-DE", "menu.title", nil); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Render of the restored uncompiled entry error = %v, want ErrKeyMissing", err)
	}
	mustCompile(t, restored, "de-DE", "menu.title")
	if out := mustRender(t, restored, "de-DE", "menu.title", nil); out != "开始游戏" {
		t.Fatalf("Render of the restored literal entry = %q, want 开始游戏", out)
	}
}

func TestConcurrentRendersAreConsistent(t *testing.T) {
	r := newRouter(t)
	mustRegister(t, r, "zh-Hans", "reward.gold", "{player} 获得 {gold} 金币")
	mustCompile(t, r, "zh-Hans", "reward.gold")

	const workers = 8
	const loops = 25
	outs := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				out, err := r.Render("zh-Hans", "reward.gold", map[string]string{"player": "阿岚", "gold": "1200"})
				if err != nil {
					errs[idx] = err
					return
				}
				outs[idx] = out
			}
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Render %d failed: %v", i, errs[i])
		}
		if outs[i] != "阿岚 获得 1200 金币" {
			t.Fatalf("concurrent Render %d = %q, want %q", i, outs[i], "阿岚 获得 1200 金币")
		}
	}
	if stats := r.Stats(); stats.Renders != workers*loops {
		t.Fatalf("Stats.Renders after concurrent renders = %d, want %d", stats.Renders, workers*loops)
	}
}
