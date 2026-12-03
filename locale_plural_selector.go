package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrLangUnknown reports a language identifier that is not registered in the
	// selector, or one that has been cleared again.
	ErrLangUnknown = errors.New("language is not registered")
	// ErrCategoryUnknown reports a plural category name that is not one of the
	// six known plural forms.
	ErrCategoryUnknown = errors.New("plural category is not known")
	// ErrRuleInvalid reports a language definition whose rule table is empty,
	// malformed or does not cover the categories the language declares.
	ErrRuleInvalid = errors.New("plural rule table is invalid")
	// ErrEntryMissing reports a catalog key without text, or a lookup for a key
	// that was never registered for the language.
	ErrEntryMissing = errors.New("catalog entry is missing")
	// ErrOtherMissing reports a lookup that could not be answered because the
	// general fallback form carries no text either.
	ErrOtherMissing = errors.New("general fallback form is missing")
	// ErrCountInvalid reports a count that cannot be classified at all, such as
	// NaN or an infinity.
	ErrCountInvalid = errors.New("count cannot be classified")
	// ErrInvalidSnapshot reports snapshot payloads that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid catalog snapshot")
)

// The six plural forms a language may use. A language declares the forms it
// requires; entries may also be stored for other known forms.
const (
	FormZero  = "zero"
	FormOne   = "one"
	FormTwo   = "two"
	FormFew   = "few"
	FormMany  = "many"
	FormOther = "other"
)

// PluralRule binds one plural form to the integer counts it selects. A rule
// selects a count when the count leaves one of Remainders modulo Mod and, if
// ExcludeMod is positive, does not leave one of ExcludeRemainders modulo
// ExcludeMod. Categories are matched in declaration order, so the first rule
// that selects a count wins. Category may name any known form; the forms a
// language declares as required need not cover every rule of its table.
type PluralRule struct {
	Category          string
	Mod               int
	Remainders        []int
	ExcludeMod        int
	ExcludeRemainders []int
}

// PluralStats is a read-only summary of the catalog: how many languages are
// registered, how many entries they hold and how many entries each plural form
// carries across the whole catalog.
type PluralStats struct {
	Languages  int
	Entries    int
	Categories map[string]int
}

type languageCatalog struct {
	categories []string
	rules      []PluralRule
	entries    map[string]map[string]string
}

// LocalePluralSelector holds plural rule tables and localized catalog entries.
// A language is defined by its identifier, the forms it requires and its rule
// table; every count is classified from the table alone, and lookups resolve
// the missing forms of a key through the general fallback form.
type LocalePluralSelector struct {
	mu        sync.RWMutex
	languages map[string]*languageCatalog
}

// NewLocalePluralSelector creates an empty selector without languages.
func NewLocalePluralSelector() *LocalePluralSelector {
	return &LocalePluralSelector{languages: make(map[string]*languageCatalog)}
}

var knownForms = map[string]struct{}{
	FormZero:  {},
	FormOne:   {},
	FormTwo:   {},
	FormFew:   {},
	FormMany:  {},
	FormOther: {},
}

func isKnownForm(category string) bool {
	_, ok := knownForms[category]
	return ok
}

// DefineLanguage registers the forms a language requires together with its
// rule table. An empty language identifier or an incomplete table is rejected
// with ErrRuleInvalid and leaves no language behind. Defining an already known
// language replaces its forms and rules as a whole.
func (s *LocalePluralSelector) DefineLanguage(lang string, categories []string, rules []PluralRule) error {
	if err := validateDefinition(lang, categories, rules); err != nil {
		return err
	}

	forms := append([]string(nil), categories...)
	table := cloneRules(rules)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.languages == nil {
		s.languages = make(map[string]*languageCatalog)
	}

	entries := make(map[string]map[string]string)
	if previous, ok := s.languages[lang]; ok {
		entries = previous.entries
	}
	s.languages[lang] = &languageCatalog{
		categories: forms,
		rules:      table,
		entries:    entries,
	}
	return nil
}

// SetEntry stores the text of one key in one plural form for a language. An
// unknown language is rejected with ErrLangUnknown; a form name outside the six
// known forms with ErrCategoryUnknown; blank text with ErrEntryMissing. Storing
// the same key and form again replaces the previous text.
func (s *LocalePluralSelector) SetEntry(lang, key, category, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	catalog, ok := s.languages[lang]
	if !ok {
		return ErrLangUnknown
	}
	if !isKnownForm(category) {
		return ErrCategoryUnknown
	}
	if strings.TrimSpace(text) == "" {
		return ErrEntryMissing
	}
	if catalog.entries == nil {
		catalog.entries = make(map[string]map[string]string)
	}
	forms, ok := catalog.entries[key]
	if !ok {
		forms = make(map[string]string)
		catalog.entries[key] = forms
	}
	forms[category] = text
	return nil
}

// CategoryOf classifies one count for a language and returns the form selected
// by its rule table. Counts are classified from the language rules alone,
// independent of the forms the language declares as required.
func (s *LocalePluralSelector) CategoryOf(lang string, count float64) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	catalog, ok := s.languages[lang]
	if !ok {
		return "", ErrLangUnknown
	}
	return classify(catalog.rules, count)
}

// Select returns the text of a key for a count: it classifies the count, uses
// the entry of that form when the language declares the form, and otherwise
// falls back to the general form. The general form is also the fallback when
// the classified form has no entry.
func (s *LocalePluralSelector) Select(lang, key string, count float64) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	catalog, ok := s.languages[lang]
	if !ok {
		return "", ErrLangUnknown
	}
	forms, ok := catalog.entries[key]
	if !ok || len(forms) == 0 {
		return "", ErrEntryMissing
	}

	category, err := classify(catalog.rules, count)
	if err != nil {
		return "", err
	}
	if declared(catalog.categories, category) {
		if text, ok := forms[category]; ok && strings.TrimSpace(text) != "" {
			return text, nil
		}
	}
	if text, ok := forms[FormOther]; ok && strings.TrimSpace(text) != "" {
		return text, nil
	}
	return "", ErrOtherMissing
}

// RequiredForm returns the forms a language declares as required, in the order
// they were declared. The call does not change any state.
func (s *LocalePluralSelector) RequiredForm(lang string) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	catalog, ok := s.languages[lang]
	if !ok {
		return nil, ErrLangUnknown
	}
	return append([]string(nil), catalog.categories...), nil
}

// MissingForm returns the required forms of a language for which a key carries
// no text, in declaration order. The call does not change any state.
func (s *LocalePluralSelector) MissingForm(lang, key string) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	catalog, ok := s.languages[lang]
	if !ok {
		return nil, ErrLangUnknown
	}
	forms, ok := catalog.entries[key]
	if !ok || len(forms) == 0 {
		return nil, ErrEntryMissing
	}
	missing := make([]string, 0, len(catalog.categories))
	for _, category := range catalog.categories {
		if text, ok := forms[category]; !ok || strings.TrimSpace(text) == "" {
			missing = append(missing, category)
		}
	}
	return missing, nil
}

// Validate checks one language definition: the required forms must contain the
// general form and every rule must be able to select at least one count.
// Validation never changes stored entries.
func (s *LocalePluralSelector) Validate(lang string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	catalog, ok := s.languages[lang]
	if !ok {
		return ErrLangUnknown
	}
	if !declared(catalog.categories, FormOther) {
		return ErrOtherMissing
	}
	if !rulesCoverDeclaredForms(catalog.categories, catalog.rules) {
		return ErrRuleInvalid
	}
	for _, rule := range catalog.rules {
		if !ruleSelectsAny(rule) {
			return ErrRuleInvalid
		}
	}
	return nil
}

// Reset drops one language together with its rule table and entries; asking the
// selector about that language afterwards reports ErrLangUnknown.
func (s *LocalePluralSelector) Reset(lang string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.languages, lang)
}

// Stats summarizes the catalog without changing it.
func (s *LocalePluralSelector) Stats() PluralStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	stats := PluralStats{
		Languages:  len(s.languages),
		Categories: make(map[string]int),
	}
	for _, catalog := range s.languages {
		for _, forms := range catalog.entries {
			stats.Entries += len(forms)
			for category := range forms {
				stats.Categories[category]++
			}
		}
	}
	return stats
}

type pluralSnapshot struct {
	Version   int                `json:"version"`
	Languages []languageSnapshot `json:"languages"`
}

type languageSnapshot struct {
	Language   string                       `json:"language"`
	Categories []string                     `json:"categories"`
	Rules      []PluralRule                 `json:"rules"`
	Entries    map[string]map[string]string `json:"entries"`
}

const snapshotVersion = 1

// Snapshot serializes the rule tables, declared forms and entries of every
// language. Repeating the call on unchanged state produces the same payload.
func (s *LocalePluralSelector) Snapshot() ([]byte, error) {
	s.mu.RLock()
	names := make([]string, 0, len(s.languages))
	for lang := range s.languages {
		names = append(names, lang)
	}
	sort.Strings(names)
	snapshot := pluralSnapshot{
		Version:   snapshotVersion,
		Languages: make([]languageSnapshot, 0, len(names)),
	}
	for _, lang := range names {
		catalog := s.languages[lang]
		snapshot.Languages = append(snapshot.Languages, languageSnapshot{
			Language:   lang,
			Categories: append([]string(nil), catalog.categories...),
			Rules:      cloneRules(catalog.rules),
			Entries:    cloneEntries(catalog.entries),
		})
	}
	s.mu.RUnlock()

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return data, nil
}

// Restore replaces the catalog with the content of a snapshot. Corrupt payloads
// are rejected with ErrInvalidSnapshot and leave the current catalog unchanged.
func (s *LocalePluralSelector) Restore(data []byte) error {
	var snapshot pluralSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}

	restored := make(map[string]*languageCatalog, len(snapshot.Languages))
	for _, language := range snapshot.Languages {
		if _, exists := restored[language.Language]; exists {
			return ErrInvalidSnapshot
		}
		if err := validateDefinition(language.Language, language.Categories, language.Rules); err != nil {
			return ErrInvalidSnapshot
		}
		for _, forms := range language.Entries {
			for category, text := range forms {
				if !isKnownForm(category) || strings.TrimSpace(text) == "" {
					return ErrInvalidSnapshot
				}
			}
		}
		restored[language.Language] = &languageCatalog{
			categories: append([]string(nil), language.Categories...),
			rules:      cloneRules(language.Rules),
			entries:    cloneEntries(language.Entries),
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.languages = restored
	return nil
}

func validateDefinition(lang string, categories []string, rules []PluralRule) error {
	if strings.TrimSpace(lang) == "" {
		return ErrRuleInvalid
	}
	if len(categories) == 0 || len(rules) == 0 {
		return ErrRuleInvalid
	}

	seen := make(map[string]struct{}, len(categories))
	for _, category := range categories {
		if !isKnownForm(category) {
			return ErrRuleInvalid
		}
		if _, duplicate := seen[category]; duplicate {
			return ErrRuleInvalid
		}
		seen[category] = struct{}{}
	}

	for _, rule := range rules {
		if !isKnownForm(rule.Category) || rule.Mod <= 0 || len(rule.Remainders) == 0 {
			return ErrRuleInvalid
		}
		for _, remainder := range rule.Remainders {
			if remainder < 0 || remainder >= rule.Mod {
				return ErrRuleInvalid
			}
		}
		if rule.ExcludeMod > 0 {
			for _, remainder := range rule.ExcludeRemainders {
				if remainder < 0 || remainder >= rule.ExcludeMod {
					return ErrRuleInvalid
				}
			}
		}
	}

	if !rulesCoverDeclaredForms(categories, rules) {
		return ErrRuleInvalid
	}
	return nil
}

func rulesCoverDeclaredForms(categories []string, rules []PluralRule) bool {
	for _, category := range categories {
		if category == FormOther {
			continue
		}
		covered := false
		for _, rule := range rules {
			if rule.Category == category {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

func declared(categories []string, category string) bool {
	for _, candidate := range categories {
		if candidate == category {
			return true
		}
	}
	return false
}

func classify(rules []PluralRule, count float64) (string, error) {
	if math.IsNaN(count) || math.IsInf(count, 0) {
		return "", ErrCountInvalid
	}
	absolute := math.Abs(count)
	integer := math.Trunc(absolute)
	if integer != absolute {
		return FormOther, nil
	}
	const maxClassifiable = float64(1 << 63)
	if integer >= maxClassifiable {
		return "", ErrCountInvalid
	}

	value := int64(integer)
	for _, rule := range rules {
		if rule.Mod <= 0 {
			continue
		}
		remainder := value % int64(rule.Mod)
		if !containsRemainder(rule.Remainders, int(remainder)) {
			continue
		}
		if rule.ExcludeMod > 0 {
			excluded := value % int64(rule.ExcludeMod)
			if containsRemainder(rule.ExcludeRemainders, int(excluded)) {
				continue
			}
		}
		return rule.Category, nil
	}
	return "", ErrCountInvalid
}

func containsRemainder(remainders []int, value int) bool {
	for _, remainder := range remainders {
		if remainder == value {
			return true
		}
	}
	return false
}

func ruleSelectsAny(rule PluralRule) bool {
	if !isKnownForm(rule.Category) || rule.Mod <= 0 || len(rule.Remainders) == 0 {
		return false
	}
	for _, remainder := range rule.Remainders {
		if remainder < 0 || remainder >= rule.Mod {
			return false
		}
	}
	if rule.ExcludeMod <= 0 {
		return true
	}
	for _, remainder := range rule.ExcludeRemainders {
		if remainder < 0 || remainder >= rule.ExcludeMod {
			return false
		}
	}

	divisor := greatestCommonDivisor(rule.Mod, rule.ExcludeMod)
	for _, remainder := range rule.Remainders {
		classSize := rule.ExcludeMod / divisor
		excluded := make(map[int]struct{})
		for _, candidate := range rule.ExcludeRemainders {
			if candidate%divisor == remainder%divisor {
				excluded[candidate] = struct{}{}
			}
		}
		if classSize-len(excluded) > 0 {
			return true
		}
	}
	return false
}

func greatestCommonDivisor(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	if a < 0 {
		return -a
	}
	return a
}

func cloneRules(rules []PluralRule) []PluralRule {
	if rules == nil {
		return nil
	}
	cloned := make([]PluralRule, len(rules))
	for i, rule := range rules {
		cloned[i] = PluralRule{
			Category:          rule.Category,
			Mod:               rule.Mod,
			Remainders:        append([]int(nil), rule.Remainders...),
			ExcludeMod:        rule.ExcludeMod,
			ExcludeRemainders: append([]int(nil), rule.ExcludeRemainders...),
		}
	}
	return cloned
}

func cloneEntries(entries map[string]map[string]string) map[string]map[string]string {
	if entries == nil {
		return nil
	}
	cloned := make(map[string]map[string]string, len(entries))
	for key, forms := range entries {
		copied := make(map[string]string, len(forms))
		for category, text := range forms {
			copied[category] = text
		}
		cloned[key] = copied
	}
	return cloned
}
