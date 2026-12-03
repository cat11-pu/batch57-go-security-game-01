package task

import (
	"errors"
	"math"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-03"
)

func newSelector(t *testing.T) *impl.LocalePluralSelector {
	t.Helper()
	s := impl.NewLocalePluralSelector()
	if s == nil {
		t.Fatal("NewLocalePluralSelector returned nil")
	}
	return s
}

func russianForms() []string {
	return []string{impl.FormOne, impl.FormFew, impl.FormMany, impl.FormOther}
}

func russianRules() []impl.PluralRule {
	return []impl.PluralRule{
		{Category: impl.FormOne, Mod: 10, Remainders: []int{1}, ExcludeMod: 100, ExcludeRemainders: []int{11}},
		{Category: impl.FormFew, Mod: 10, Remainders: []int{2, 3, 4}, ExcludeMod: 100, ExcludeRemainders: []int{12, 13, 14}},
		{Category: impl.FormMany, Mod: 10, Remainders: []int{0, 5, 6, 7, 8, 9}},
		{Category: impl.FormMany, Mod: 100, Remainders: []int{11, 12, 13, 14}},
	}
}

func mustDefine(t *testing.T, s *impl.LocalePluralSelector, lang string, forms []string, rules []impl.PluralRule) {
	t.Helper()
	if err := s.DefineLanguage(lang, forms, rules); err != nil {
		t.Fatalf("DefineLanguage(%q) failed: %v", lang, err)
	}
}

func defineRussian(t *testing.T, s *impl.LocalePluralSelector) {
	t.Helper()
	mustDefine(t, s, "ru", russianForms(), russianRules())
}

func mustSetEntry(t *testing.T, s *impl.LocalePluralSelector, lang, key, form, text string) {
	t.Helper()
	if err := s.SetEntry(lang, key, form, text); err != nil {
		t.Fatalf("SetEntry(%q, %q, %q) failed: %v", lang, key, form, err)
	}
}

func mustCategoryOf(t *testing.T, s *impl.LocalePluralSelector, lang string, count float64) string {
	t.Helper()
	form, err := s.CategoryOf(lang, count)
	if err != nil {
		t.Fatalf("CategoryOf(%q, %v) failed: %v", lang, count, err)
	}
	return form
}

func mustSelect(t *testing.T, s *impl.LocalePluralSelector, lang, key string, count float64) string {
	t.Helper()
	text, err := s.Select(lang, key, count)
	if err != nil {
		t.Fatalf("Select(%q, %q, %v) failed: %v", lang, key, count, err)
	}
	return text
}

func TestCategoryOfMatchesRulesAndDecimals(t *testing.T) {
	s := newSelector(t)
	defineRussian(t, s)

	cases := []struct {
		count float64
		want  string
	}{
		{1, impl.FormOne},
		{2, impl.FormFew},
		{5, impl.FormMany},
		{1.5, impl.FormOther},
	}
	for _, c := range cases {
		got, err := s.CategoryOf("ru", c.count)
		if err != nil {
			t.Fatalf("CategoryOf(ru, %v) failed: %v", c.count, err)
		}
		if got != c.want {
			t.Fatalf("CategoryOf(ru, %v) = %q, want %q", c.count, got, c.want)
		}
	}
	if _, err := s.CategoryOf("ru", math.NaN()); !errors.Is(err, impl.ErrCountInvalid) {
		t.Fatalf("CategoryOf with NaN error = %v, want ErrCountInvalid", err)
	}
	if _, err := s.CategoryOf("ru", math.Inf(-1)); !errors.Is(err, impl.ErrCountInvalid) {
		t.Fatalf("CategoryOf with an infinity error = %v, want ErrCountInvalid", err)
	}
}

func TestCategoryTableHandlesRemaindersAndExclusions(t *testing.T) {
	s := newSelector(t)
	defineRussian(t, s)

	cases := []struct {
		count float64
		want  string
	}{
		{21, impl.FormOne},
		{22, impl.FormFew},
		{25, impl.FormMany},
		{11, impl.FormMany},
		{12, impl.FormMany},
	}
	for _, c := range cases {
		got, err := s.CategoryOf("ru", c.count)
		if err != nil {
			t.Fatalf("CategoryOf(ru, %v) failed: %v", c.count, err)
		}
		if got != c.want {
			t.Fatalf("CategoryOf(ru, %v) = %q, want %q", c.count, got, c.want)
		}
	}
}

func TestDefineLanguageRejectsIncompleteDefinition(t *testing.T) {
	s := newSelector(t)
	defineRussian(t, s)

	if err := s.DefineLanguage("", russianForms(), russianRules()); !errors.Is(err, impl.ErrRuleInvalid) {
		t.Fatalf("DefineLanguage with a blank identifier error = %v, want ErrRuleInvalid", err)
	}

	partial := []impl.PluralRule{{Category: impl.FormOne, Mod: 10, Remainders: []int{1}}}
	if err := s.DefineLanguage("ru", russianForms(), partial); !errors.Is(err, impl.ErrRuleInvalid) {
		t.Fatalf("DefineLanguage without rules for every declared form error = %v, want ErrRuleInvalid", err)
	}
	if got := mustCategoryOf(t, s, "ru", 2); got != impl.FormFew {
		t.Fatalf("CategoryOf after a rejected redefinition = %q, want %q", got, impl.FormFew)
	}

	zeroMod := []impl.PluralRule{{Category: impl.FormOne, Mod: 0, Remainders: []int{1}}}
	if err := s.DefineLanguage("xx", []string{impl.FormOne, impl.FormOther}, zeroMod); !errors.Is(err, impl.ErrRuleInvalid) {
		t.Fatalf("DefineLanguage with a zero modulus error = %v, want ErrRuleInvalid", err)
	}
	outOfRange := []impl.PluralRule{{Category: impl.FormOne, Mod: 10, Remainders: []int{10}}}
	if err := s.DefineLanguage("xx", []string{impl.FormOne, impl.FormOther}, outOfRange); !errors.Is(err, impl.ErrRuleInvalid) {
		t.Fatalf("DefineLanguage with a remainder past its modulus error = %v, want ErrRuleInvalid", err)
	}
	if _, err := s.CategoryOf("xx", 1); !errors.Is(err, impl.ErrLangUnknown) {
		t.Fatalf("CategoryOf on a language never accepted error = %v, want ErrLangUnknown", err)
	}
}

func TestDefineLanguageReplacesPreviousRules(t *testing.T) {
	s := newSelector(t)
	coarse := []impl.PluralRule{
		{Category: impl.FormOne, Mod: 10, Remainders: []int{1}},
		{Category: impl.FormFew, Mod: 10, Remainders: []int{2}},
		{Category: impl.FormMany, Mod: 10, Remainders: []int{3}},
	}
	mustDefine(t, s, "ru", russianForms(), coarse)
	if got := mustCategoryOf(t, s, "ru", 2); got != impl.FormFew {
		t.Fatalf("CategoryOf(ru, 2) with the first table = %q, want %q", got, impl.FormFew)
	}
	if got := mustCategoryOf(t, s, "ru", 3); got != impl.FormMany {
		t.Fatalf("CategoryOf(ru, 3) with the first table = %q, want %q", got, impl.FormMany)
	}

	defineRussian(t, s)
	if got := mustCategoryOf(t, s, "ru", 3); got != impl.FormFew {
		t.Fatalf("CategoryOf(ru, 3) after redefinition = %q, want %q", got, impl.FormFew)
	}
	if got := mustCategoryOf(t, s, "ru", 5); got != impl.FormMany {
		t.Fatalf("CategoryOf(ru, 5) after redefinition = %q, want %q", got, impl.FormMany)
	}
	if got := mustCategoryOf(t, s, "ru", 21); got != impl.FormOne {
		t.Fatalf("CategoryOf(ru, 21) after redefinition = %q, want %q", got, impl.FormOne)
	}
}

func TestUnknownLanguageRejectedEverywhere(t *testing.T) {
	s := newSelector(t)

	if _, err := s.CategoryOf("zz", 2); !errors.Is(err, impl.ErrLangUnknown) {
		t.Fatalf("CategoryOf on an unknown language error = %v, want ErrLangUnknown", err)
	}
	if _, err := s.Select("zz", "sword", 2); !errors.Is(err, impl.ErrLangUnknown) {
		t.Fatalf("Select on an unknown language error = %v, want ErrLangUnknown", err)
	}
	if _, err := s.RequiredForm("zz"); !errors.Is(err, impl.ErrLangUnknown) {
		t.Fatalf("RequiredForm on an unknown language error = %v, want ErrLangUnknown", err)
	}
	if _, err := s.MissingForm("zz", "sword"); !errors.Is(err, impl.ErrLangUnknown) {
		t.Fatalf("MissingForm on an unknown language error = %v, want ErrLangUnknown", err)
	}
	if err := s.Validate("zz"); !errors.Is(err, impl.ErrLangUnknown) {
		t.Fatalf("Validate on an unknown language error = %v, want ErrLangUnknown", err)
	}
	s.Reset("zz")

	defineRussian(t, s)
	if _, err := s.CategoryOf("zz", 2); !errors.Is(err, impl.ErrLangUnknown) {
		t.Fatalf("CategoryOf on a language still not registered error = %v, want ErrLangUnknown", err)
	}
}

func TestUnknownKeyReportsEntryMissing(t *testing.T) {
	s := newSelector(t)
	defineRussian(t, s)
	mustSetEntry(t, s, "ru", "sword", impl.FormOther, "предметов")

	if _, err := s.Select("ru", "ghost", 2); !errors.Is(err, impl.ErrEntryMissing) {
		t.Fatalf("Select on an unregistered key error = %v, want ErrEntryMissing", err)
	}
	if _, err := s.MissingForm("ru", "ghost"); !errors.Is(err, impl.ErrEntryMissing) {
		t.Fatalf("MissingForm on an unregistered key error = %v, want ErrEntryMissing", err)
	}
	if got := mustSelect(t, s, "ru", "sword", 2); got != "предметов" {
		t.Fatalf("Select on the registered key = %q, want the fallback text", got)
	}
	if _, err := s.MissingForm("ru", "ghost"); !errors.Is(err, impl.ErrEntryMissing) {
		t.Fatalf("MissingForm on an unregistered key after a successful lookup error = %v, want ErrEntryMissing", err)
	}
}

func TestSetEntryValidationAndLastWriteWins(t *testing.T) {
	s := newSelector(t)
	defineRussian(t, s)

	if err := s.SetEntry("zz", "sword", impl.FormOther, "x"); !errors.Is(err, impl.ErrLangUnknown) {
		t.Fatalf("SetEntry on an unknown language error = %v, want ErrLangUnknown", err)
	}
	if err := s.SetEntry("ru", "sword", "plural", "x"); !errors.Is(err, impl.ErrCategoryUnknown) {
		t.Fatalf("SetEntry with an unknown form error = %v, want ErrCategoryUnknown", err)
	}
	if err := s.SetEntry("ru", "sword", impl.FormOther, ""); !errors.Is(err, impl.ErrEntryMissing) {
		t.Fatalf("SetEntry with blank text error = %v, want ErrEntryMissing", err)
	}
	if stats := s.Stats(); stats.Entries != 0 {
		t.Fatalf("Stats after rejected writes = %+v, want no entries", stats)
	}
	if _, err := s.Select("ru", "sword", 2); !errors.Is(err, impl.ErrEntryMissing) {
		t.Fatalf("Select after rejected writes error = %v, want ErrEntryMissing", err)
	}

	mustSetEntry(t, s, "ru", "sword", impl.FormFew, "меча")
	mustSetEntry(t, s, "ru", "sword", impl.FormOther, "предметов")
	mustSetEntry(t, s, "ru", "sword", impl.FormFew, "мечей-мало")
	if got := mustSelect(t, s, "ru", "sword", 2); got != "мечей-мало" {
		t.Fatalf("Select after a repeated write = %q, want the last text", got)
	}
	if got := mustSelect(t, s, "ru", "sword", 5); got != "предметов" {
		t.Fatalf("Select for an unwritten form = %q, want the fallback text", got)
	}
	if stats := s.Stats(); stats.Entries != 2 {
		t.Fatalf("Stats after two written forms = %+v, want two entries", stats)
	}
}

func TestSelectFallsBackToOther(t *testing.T) {
	s := newSelector(t)
	defineRussian(t, s)
	mustSetEntry(t, s, "ru", "sword", impl.FormOther, "предметов")

	for _, count := range []float64{2, 5, 21} {
		if got := mustSelect(t, s, "ru", "sword", count); got != "предметов" {
			t.Fatalf("Select(ru, sword, %v) with only the general form = %q, want the general text", count, got)
		}
	}

	mustSetEntry(t, s, "ru", "sword", impl.FormFew, "предмета")
	if got := mustSelect(t, s, "ru", "sword", 2); got != "предмета" {
		t.Fatalf("Select(ru, sword, 2) with a written few form = %q, want the few text", got)
	}
	if got := mustSelect(t, s, "ru", "sword", 5); got != "предметов" {
		t.Fatalf("Select(ru, sword, 5) without a many form = %q, want the general text", got)
	}
	if got := mustCategoryOf(t, s, "ru", 2); got != impl.FormFew {
		t.Fatalf("CategoryOf(ru, 2) after a fallback lookup = %q, want %q", got, impl.FormFew)
	}
}

func TestSelectReportsOtherMissing(t *testing.T) {
	s := newSelector(t)
	defineRussian(t, s)
	mustSetEntry(t, s, "ru", "elixir", impl.FormFew, "флакона")

	if got := mustSelect(t, s, "ru", "elixir", 2); got != "флакона" {
		t.Fatalf("Select(ru, elixir, 2) = %q, want the few text", got)
	}
	if _, err := s.Select("ru", "elixir", 5); !errors.Is(err, impl.ErrOtherMissing) {
		t.Fatalf("Select without a general form error = %v, want ErrOtherMissing", err)
	}
	if _, err := s.Select("ru", "elixir", 1); !errors.Is(err, impl.ErrOtherMissing) {
		t.Fatalf("Select for a written form and no general form error = %v, want ErrOtherMissing", err)
	}

	mustSetEntry(t, s, "ru", "elixir", impl.FormOther, "флаконов")
	if got := mustSelect(t, s, "ru", "elixir", 5); got != "флаконов" {
		t.Fatalf("Select after writing the general form = %q, want the general text", got)
	}
	if got := mustSelect(t, s, "ru", "elixir", 1); got != "флаконов" {
		t.Fatalf("Select for another unwritten form = %q, want the general text", got)
	}
}

func TestUndeclaredCategoryEntriesNeverHitOnSelect(t *testing.T) {
	s := newSelector(t)
	forms := []string{impl.FormOne, impl.FormMany, impl.FormOther}
	rules := []impl.PluralRule{
		{Category: impl.FormOne, Mod: 10, Remainders: []int{1}},
		{Category: impl.FormMany, Mod: 10, Remainders: []int{5}},
		{Category: impl.FormFew, Mod: 10, Remainders: []int{2, 3, 4}},
	}
	mustDefine(t, s, "sam", forms, rules)
	mustSetEntry(t, s, "sam", "shard", impl.FormFew, "мало")
	mustSetEntry(t, s, "sam", "shard", impl.FormOther, "много")

	if got := mustSelect(t, s, "sam", "shard", 3); got != "много" {
		t.Fatalf("Select for a form the language does not declare = %q, want the general text", got)
	}
	if got := mustSelect(t, s, "sam", "shard", 5); got != "много" {
		t.Fatalf("Select for a declared form without text = %q, want the general text", got)
	}
	required, err := s.RequiredForm("sam")
	if err != nil {
		t.Fatalf("RequiredForm(sam) failed: %v", err)
	}
	if !reflect.DeepEqual(required, forms) {
		t.Fatalf("RequiredForm(sam) = %v, want the declared forms %v", required, forms)
	}
	stats := s.Stats()
	if stats.Entries != 2 || stats.Categories[impl.FormFew] != 1 {
		t.Fatalf("Stats = %+v, want both entries counted, including the undeclared form", stats)
	}
}

func TestRequiredFormAndMissingFormKeepOrder(t *testing.T) {
	s := newSelector(t)
	forms := []string{impl.FormOther, impl.FormOne, impl.FormTwo, impl.FormFew, impl.FormMany}
	rules := []impl.PluralRule{
		{Category: impl.FormOne, Mod: 10, Remainders: []int{1}},
		{Category: impl.FormTwo, Mod: 10, Remainders: []int{2}},
		{Category: impl.FormFew, Mod: 10, Remainders: []int{3, 4}},
		{Category: impl.FormMany, Mod: 10, Remainders: []int{0, 5, 6, 7, 8, 9}},
	}
	mustDefine(t, s, "cel", forms, rules)

	required, err := s.RequiredForm("cel")
	if err != nil {
		t.Fatalf("RequiredForm(cel) failed: %v", err)
	}
	if !reflect.DeepEqual(required, forms) {
		t.Fatalf("RequiredForm(cel) = %v, want %v", required, forms)
	}

	mustSetEntry(t, s, "cel", "orb", impl.FormOne, "одна")
	mustSetEntry(t, s, "cel", "orb", impl.FormTwo, "две")

	wantMissing := []string{impl.FormOther, impl.FormFew, impl.FormMany}
	missing, err := s.MissingForm("cel", "orb")
	if err != nil {
		t.Fatalf("MissingForm(cel, orb) failed: %v", err)
	}
	if !reflect.DeepEqual(missing, wantMissing) {
		t.Fatalf("MissingForm(cel, orb) = %v, want %v", missing, wantMissing)
	}

	again, err := s.RequiredForm("cel")
	if err != nil {
		t.Fatalf("second RequiredForm(cel) failed: %v", err)
	}
	if !reflect.DeepEqual(again, forms) {
		t.Fatalf("second RequiredForm(cel) = %v, want %v", again, forms)
	}
	missingAgain, err := s.MissingForm("cel", "orb")
	if err != nil {
		t.Fatalf("second MissingForm(cel, orb) failed: %v", err)
	}
	if !reflect.DeepEqual(missingAgain, wantMissing) {
		t.Fatalf("second MissingForm(cel, orb) = %v, want %v", missingAgain, wantMissing)
	}
	if stats := s.Stats(); stats.Entries != 2 {
		t.Fatalf("Stats after two read-only calls = %+v, want two entries", stats)
	}
}

func TestValidateReportsCoverageAndContradiction(t *testing.T) {
	s := newSelector(t)
	forms := []string{impl.FormOne, impl.FormFew, impl.FormMany}
	rules := []impl.PluralRule{
		{Category: impl.FormOne, Mod: 10, Remainders: []int{1}},
		{Category: impl.FormFew, Mod: 10, Remainders: []int{2, 3, 4}},
		{Category: impl.FormMany, Mod: 10, Remainders: []int{0, 5, 6, 7, 8, 9}},
	}
	mustDefine(t, s, "nor", forms, rules)
	mustSetEntry(t, s, "nor", "key", impl.FormOne, "одна")
	mustSetEntry(t, s, "nor", "key", impl.FormOther, "прочее")

	if err := s.Validate("nor"); !errors.Is(err, impl.ErrOtherMissing) {
		t.Fatalf("Validate without a general form error = %v, want ErrOtherMissing", err)
	}
	if got := mustSelect(t, s, "nor", "key", 1); got != "одна" {
		t.Fatalf("Select after a failed validation = %q, want the stored text", got)
	}
	missing, err := s.MissingForm("nor", "key")
	if err != nil {
		t.Fatalf("MissingForm after a failed validation failed: %v", err)
	}
	if len(missing) != 2 {
		t.Fatalf("MissingForm after a failed validation = %v, want the two uncovered forms", missing)
	}
	if stats := s.Stats(); stats.Entries != 2 {
		t.Fatalf("Stats after a failed validation = %+v, want two entries", stats)
	}

	blocked := newSelector(t)
	blockedForms := []string{impl.FormOne, impl.FormMany, impl.FormOther}
	blockedRules := []impl.PluralRule{
		{Category: impl.FormOne, Mod: 10, Remainders: []int{1}},
		{Category: impl.FormMany, Mod: 10, Remainders: []int{5, 6}, ExcludeMod: 10, ExcludeRemainders: []int{5, 6}},
	}
	mustDefine(t, blocked, "con", blockedForms, blockedRules)
	mustSetEntry(t, blocked, "con", "key", impl.FormOne, "одна")
	mustSetEntry(t, blocked, "con", "key", impl.FormMany, "много")
	mustSetEntry(t, blocked, "con", "key", impl.FormOther, "прочее")
	if err := blocked.Validate("con"); !errors.Is(err, impl.ErrRuleInvalid) {
		t.Fatalf("Validate with a rule that can never select a count error = %v, want ErrRuleInvalid", err)
	}
	if missing, err := blocked.MissingForm("con", "key"); err != nil || len(missing) != 0 {
		t.Fatalf("MissingForm after a contradictory table = %v/%v, want no missing form", missing, err)
	}
	if stats := blocked.Stats(); stats.Entries != 3 {
		t.Fatalf("Stats after a contradictory table = %+v, want three entries", stats)
	}

	defineRussian(t, s)
	if err := s.Validate("ru"); err != nil {
		t.Fatalf("Validate on a complete language failed: %v", err)
	}
}

func TestStatsSummarizesCatalog(t *testing.T) {
	s := newSelector(t)
	defineRussian(t, s)
	mustSetEntry(t, s, "ru", "sword", impl.FormOne, "меч")
	mustSetEntry(t, s, "ru", "sword", impl.FormFew, "меча")
	mustSetEntry(t, s, "ru", "sword", impl.FormMany, "мечей")
	mustSetEntry(t, s, "ru", "sword", impl.FormOther, "предметов")

	forms := []string{impl.FormOne, impl.FormMany, impl.FormOther}
	rules := []impl.PluralRule{
		{Category: impl.FormOne, Mod: 10, Remainders: []int{1}},
		{Category: impl.FormMany, Mod: 10, Remainders: []int{5}},
		{Category: impl.FormFew, Mod: 10, Remainders: []int{2, 3, 4}},
	}
	mustDefine(t, s, "sam", forms, rules)
	mustSetEntry(t, s, "sam", "shard", impl.FormFew, "мало")
	mustSetEntry(t, s, "sam", "shard", impl.FormOther, "много")

	stats := s.Stats()
	if stats.Languages != 2 || stats.Entries != 6 {
		t.Fatalf("Stats = %+v, want two languages with six entries", stats)
	}
	wantCounts := map[string]int{
		impl.FormOne:   1,
		impl.FormFew:   2,
		impl.FormMany:  1,
		impl.FormOther: 2,
	}
	if !reflect.DeepEqual(stats.Categories, wantCounts) {
		t.Fatalf("Stats.Categories = %v, want %v", stats.Categories, wantCounts)
	}
	if second := s.Stats(); !reflect.DeepEqual(second, stats) {
		t.Fatalf("second Stats = %+v, want the unchanged summary %+v", second, stats)
	}
}

func TestSnapshotRestoreKeepsRulesAndEntries(t *testing.T) {
	s := newSelector(t)
	defineRussian(t, s)
	mustSetEntry(t, s, "ru", "sword", impl.FormFew, "меча")
	mustSetEntry(t, s, "ru", "sword", impl.FormOther, "предметов")
	mustSetEntry(t, s, "ru", "elixir", impl.FormOne, "эликсир")

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := s.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if got := mustSelect(t, s, "ru", "sword", 2); got != "меча" {
		t.Fatalf("Select after a rejected Restore = %q, want the untouched text", got)
	}

	restored := newSelector(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := mustCategoryOf(t, restored, "ru", 2); got != impl.FormFew {
		t.Fatalf("CategoryOf(ru, 2) after Restore = %q, want %q", got, impl.FormFew)
	}
	if got := mustCategoryOf(t, restored, "ru", 5); got != impl.FormMany {
		t.Fatalf("CategoryOf(ru, 5) after Restore = %q, want %q", got, impl.FormMany)
	}
	if got := mustCategoryOf(t, restored, "ru", 21); got != impl.FormOne {
		t.Fatalf("CategoryOf(ru, 21) after Restore = %q, want %q", got, impl.FormOne)
	}
	if got := mustSelect(t, restored, "ru", "sword", 2); got != "меча" {
		t.Fatalf("Select(ru, sword, 2) after Restore = %q, want the few text", got)
	}
	if got := mustSelect(t, restored, "ru", "sword", 5); got != "предметов" {
		t.Fatalf("Select(ru, sword, 5) after Restore = %q, want the general text", got)
	}
	if got := mustSelect(t, restored, "ru", "elixir", 21); got != "эликсир" {
		t.Fatalf("Select(ru, elixir, 21) after Restore = %q, want the one text", got)
	}
	required, err := restored.RequiredForm("ru")
	if err != nil {
		t.Fatalf("RequiredForm(ru) after Restore failed: %v", err)
	}
	if !reflect.DeepEqual(required, russianForms()) {
		t.Fatalf("RequiredForm(ru) after Restore = %v, want %v", required, russianForms())
	}
	missing, err := restored.MissingForm("ru", "elixir")
	if err != nil {
		t.Fatalf("MissingForm(ru, elixir) after Restore failed: %v", err)
	}
	if !reflect.DeepEqual(missing, []string{impl.FormFew, impl.FormMany, impl.FormOther}) {
		t.Fatalf("MissingForm(ru, elixir) after Restore = %v, want the uncovered forms", missing)
	}
	if stats := restored.Stats(); stats.Languages != 1 || stats.Entries != 3 {
		t.Fatalf("Stats after Restore = %+v, want one language with three entries", stats)
	}

	restored.Reset("ru")
	if _, err := restored.CategoryOf("ru", 2); !errors.Is(err, impl.ErrLangUnknown) {
		t.Fatalf("CategoryOf after Reset error = %v, want ErrLangUnknown", err)
	}
	if stats := restored.Stats(); stats.Languages != 0 || stats.Entries != 0 {
		t.Fatalf("Stats after Reset = %+v, want an empty catalog", stats)
	}
}

func TestConcurrentDefinitionIsAtomic(t *testing.T) {
	s := newSelector(t)
	forms := russianForms()
	rules := russianRules()

	type observation struct {
		err      error
		required []string
		form     string
	}

	const readers = 8
	const loops = 100
	start := make(chan struct{})
	results := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				required, err := s.RequiredForm("ru")
				if err != nil {
					results <- observation{err: err}
					runtime.Gosched()
					continue
				}
				form, err := s.CategoryOf("ru", 2)
				results <- observation{err: err, required: required, form: form}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	if err := s.DefineLanguage("ru", forms, rules); err != nil {
		t.Fatalf("DefineLanguage during concurrent reads failed: %v", err)
	}
	wg.Wait()
	close(results)

	seen := 0
	for obs := range results {
		seen++
		if errors.Is(obs.err, impl.ErrLangUnknown) {
			continue
		}
		if obs.err != nil {
			t.Fatalf("a concurrent reader failed during the definition: %v", obs.err)
		}
		if !reflect.DeepEqual(obs.required, forms) {
			t.Fatalf("a reader observed the forms %v during the definition, want %v", obs.required, forms)
		}
		if obs.form != impl.FormFew {
			t.Fatalf("a reader classified 2 as %q during the definition, want %q", obs.form, impl.FormFew)
		}
	}
	if seen != readers*loops {
		t.Fatalf("collected %d observations, want %d", seen, readers*loops)
	}
	if got := mustCategoryOf(t, s, "ru", 5); got != impl.FormMany {
		t.Fatalf("CategoryOf(ru, 5) after the concurrent definition = %q, want %q", got, impl.FormMany)
	}
}
