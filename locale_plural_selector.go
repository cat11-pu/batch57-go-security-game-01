package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// LocalePluralSelector holds plural rule tables and localized catalog entries.
// A language is defined by its identifier, the forms it requires and its rule
// table; every count is classified from the table alone, and lookups resolve
// the missing forms of a key through the general fallback form.
type LocalePluralSelector struct{}

// NewLocalePluralSelector creates an empty selector without languages.
func NewLocalePluralSelector() *LocalePluralSelector {
	return &LocalePluralSelector{}
}

// DefineLanguage registers the forms a language requires together with its
// rule table. An empty language identifier or an incomplete table is rejected
// with ErrRuleInvalid and leaves no language behind. Defining an already known
// language replaces its forms and rules as a whole.
func (s *LocalePluralSelector) DefineLanguage(lang string, categories []string, rules []PluralRule) error {
	return errNotImplemented
}

// SetEntry stores the text of one key in one plural form for a language. An
// unknown language is rejected with ErrLangUnknown; a form name outside the six
// known forms with ErrCategoryUnknown; blank text with ErrEntryMissing. Storing
// the same key and form again replaces the previous text.
func (s *LocalePluralSelector) SetEntry(lang, key, category, text string) error {
	return errNotImplemented
}

// CategoryOf classifies one count for a language and returns the form selected
// by its rule table. Counts are classified from the language rules alone,
// independent of the forms the language declares as required.
func (s *LocalePluralSelector) CategoryOf(lang string, count float64) (string, error) {
	return "", errNotImplemented
}

// Select returns the text of a key for a count: it classifies the count, uses
// the entry of that form when the language declares the form, and otherwise
// falls back to the general form. The general form is also the fallback when
// the classified form has no entry.
func (s *LocalePluralSelector) Select(lang, key string, count float64) (string, error) {
	return "", errNotImplemented
}

// RequiredForm returns the forms a language declares as required, in the order
// they were declared. The call does not change any state.
func (s *LocalePluralSelector) RequiredForm(lang string) ([]string, error) {
	return nil, errNotImplemented
}

// MissingForm returns the required forms of a language for which a key carries
// no text, in declaration order. The call does not change any state.
func (s *LocalePluralSelector) MissingForm(lang, key string) ([]string, error) {
	return nil, errNotImplemented
}

// Validate checks one language definition: the required forms must contain the
// general form and every rule must be able to select at least one count.
// Validation never changes stored entries.
func (s *LocalePluralSelector) Validate(lang string) error {
	return errNotImplemented
}

// Reset drops one language together with its rule table and entries; asking the
// selector about that language afterwards reports ErrLangUnknown.
func (s *LocalePluralSelector) Reset(lang string) {}

// Stats summarizes the catalog without changing it.
func (s *LocalePluralSelector) Stats() PluralStats {
	return PluralStats{}
}

// Snapshot serializes the rule tables, declared forms and entries of every
// language. Repeating the call on unchanged state produces the same payload.
func (s *LocalePluralSelector) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the catalog with the content of a snapshot. Corrupt payloads
// are rejected with ErrInvalidSnapshot and leave the current catalog unchanged.
func (s *LocalePluralSelector) Restore(data []byte) error {
	return errNotImplemented
}
