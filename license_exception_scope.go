package task

import (
	"errors"
	"sync"
)

// errNotImplemented is returned by every entry point that still has to be
// written.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrEmptyTerm reports an expression that carries no license item at all.
	ErrEmptyTerm = errors.New("empty license expression")
	// ErrBadExpression reports an expression that cannot be tokenized or
	// parsed: unbalanced parentheses, a missing operand, or WITH without an
	// exception name.
	ErrBadExpression = errors.New("malformed license expression")
	// ErrUnknownException reports a WITH exception that was never registered.
	ErrUnknownException = errors.New("unknown license exception")
	// ErrExceptionScope reports an exception that is attached outside the one
	// license item it may narrow, or a removal that does not belong to that
	// item.
	ErrExceptionScope = errors.New("exception applied outside its license item")
	// ErrDuplicateException reports a second registration of the same
	// exception name.
	ErrDuplicateException = errors.New("license exception already registered")
	// ErrExceptionBudget reports a registration that would grow the exception
	// table past its configured limit.
	ErrExceptionBudget = errors.New("license exception table is full")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid license exception snapshot")
)

// Node kinds of a parsed license expression.
const (
	// TermLicense is a bare license item such as "MIT".
	TermLicense = "license"
	// TermWith is one license item narrowed by one exception. Children holds
	// exactly the single item the exception is bound to.
	TermWith = "with"
	// TermAnd is a conjunction. Children keep their original order.
	TermAnd = "and"
	// TermOr is a choice. Children keep their original order.
	TermOr = "or"
)

// Obligation names produced by the built-in license table.
const (
	OblAttribution      = "attribution"
	OblNotice           = "notice"
	OblNoEndorsement    = "no-endorsement"
	OblPatentGrant      = "patent-grant"
	OblStateChanges     = "state-changes"
	OblSourceDisclosure = "source-disclosure"
	OblCopyleft         = "copyleft"
	OblRelinkRight      = "relink-right"
)

// licenseObligations maps a license item to the obligations it carries before
// any exception is applied. Licenses outside this table carry no obligations,
// so an exception can never narrow them.
var licenseObligations = map[string][]string{
	"MIT":           {OblAttribution, OblNotice},
	"ISC":           {OblAttribution, OblNotice},
	"BSD-3-Clause":  {OblAttribution, OblNotice, OblNoEndorsement},
	"Apache-2.0":    {OblAttribution, OblNotice, OblPatentGrant, OblStateChanges},
	"GPL-2.0-only":  {OblAttribution, OblNotice, OblSourceDisclosure, OblCopyleft},
	"GPL-3.0-only":  {OblAttribution, OblNotice, OblSourceDisclosure, OblCopyleft, OblPatentGrant},
	"LGPL-2.1-only": {OblAttribution, OblNotice, OblSourceDisclosure, OblRelinkRight},
	"MPL-2.0":       {OblAttribution, OblNotice, OblSourceDisclosure},
}

// Term is one node of a parsed license expression.
type Term struct {
	// Kind is one of TermLicense, TermWith, TermAnd or TermOr.
	Kind string
	// License is the license identifier when Kind is TermLicense.
	License string
	// Exception is the exception name carried by a TermWith node.
	Exception string
	// Children holds the operands of a TermWith, TermAnd or TermOr node. A
	// repeated operator is collected into one node, so "A AND B AND C" has
	// three children in source order.
	Children []Term
}

// Binding records that one exception was attached to one license item. The
// pair is recorded once, in first-seen order, and survives snapshots.
type Binding struct {
	Item      string
	Exception string
}

// Stats summarizes the audited activity of one scope.
type Stats struct {
	// Exceptions is the number of registered exception names.
	Exceptions int
	// Bindings is the number of distinct license-item/exception pairs seen.
	Bindings int
	// Parsed counts successful Parse calls.
	Parsed int
	// Normalized counts successful Normalize calls.
	Normalized int
	// Applied counts successful Apply calls, including a repeat that leaves an
	// item unchanged.
	Applied int
	// ScopeHits counts license-item/exception bindings actually attached: one
	// per WITH node produced by Parse plus one per Apply that attaches a new
	// exception. A repeat that returns the already-bound item does not count.
	ScopeHits int
}

// LicenseExceptionScope decides where a WITH exception may act inside a
// license expression. An exception narrows exactly one adjacent license item;
// it never widens to an AND/OR combination.
type LicenseExceptionScope struct {
	mu            sync.RWMutex
	maxExceptions int
}

// NewLicenseExceptionScope creates a scope whose exception table accepts at
// most maxExceptions names. A non-positive limit refuses every registration.
func NewLicenseExceptionScope(maxExceptions int) *LicenseExceptionScope {
	return &LicenseExceptionScope{maxExceptions: maxExceptions}
}

// RegisterException adds one exception and the obligations it removes. The
// name and the removal list must be non-blank and free of duplicates;
// otherwise ErrBadExpression is returned and the table is unchanged. A name
// that is already registered returns ErrDuplicateException before the budget
// is checked, and a table already at its limit returns ErrExceptionBudget.
func (s *LicenseExceptionScope) RegisterException(name string, removes []string) error {
	return errNotImplemented
}

// Parse turns an expression into a term. It returns ErrEmptyTerm for a blank
// input and ErrBadExpression for unbalanced parentheses, a missing operand or
// WITH without a name. WITH binds only the license item it directly follows.
// An exception that is not registered yet is still recorded: unknown
// exceptions are rejected when the bound item is evaluated, not here.
func (s *LicenseExceptionScope) Parse(expression string) (Term, error) {
	return Term{}, errNotImplemented
}

// Normalize returns a structurally stable copy of the term. Normalizing twice
// yields the same term, items keep their original order and every WITH
// binding keeps its exception and its owning item.
func (s *LicenseExceptionScope) Normalize(term Term) (Term, error) {
	return Term{}, errNotImplemented
}

// Obligations returns the obligations that remain after every bound exception
// removed what it declares, de-duplicated and sorted by name. AND branches are
// merged; OR branches keep their identity for Explain but contribute their
// obligations to the answer. An unknown exception returns ErrUnknownException
// and a removal outside the bound item returns ErrExceptionScope.
func (s *LicenseExceptionScope) Obligations(term Term) ([]string, error) {
	return nil, errNotImplemented
}

// Apply binds one registered exception to a single license item. The item is
// returned as a TermWith node. Removals that do not belong to that item fail
// with ErrExceptionScope and leave the term untouched. Applying an exception
// the item already carries returns the item unchanged. A combination (AND or
// OR) cannot take an exception directly: that returns ErrExceptionScope.
func (s *LicenseExceptionScope) Apply(term Term, exception string) (Term, error) {
	return Term{}, errNotImplemented
}

// Explain renders the term for a reader: a license carrying an exception is
// written as "<item> WITH <exception> [scope <item>]" so the owning item is
// explicit, and an OR combination is written as "one of (<branch> OR ...)".
func (s *LicenseExceptionScope) Explain(term Term) string {
	return ""
}

// Exceptions returns the registered exception names in ascending order.
func (s *LicenseExceptionScope) Exceptions() []string {
	return nil
}

// Validate checks that every WITH binds an existing license item, that every
// removal belongs to that item and that no unknown exception is accepted. It
// never changes the term.
func (s *LicenseExceptionScope) Validate(term Term) error {
	return errNotImplemented
}

// Snapshot serializes the exception table, the recorded bindings, the
// obligations handed out so far and the activity counters.
func (s *LicenseExceptionScope) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the scope content with a snapshot. Malformed data returns
// ErrInvalidSnapshot and leaves the current content untouched. The configured
// exception limit only refuses new registrations, so a restored table may be
// larger than the limit.
func (s *LicenseExceptionScope) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the audited counters of the scope.
func (s *LicenseExceptionScope) Stats() Stats {
	return Stats{}
}
