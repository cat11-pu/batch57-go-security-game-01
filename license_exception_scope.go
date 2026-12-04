package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

	// exceptions maps a registered exception name to the obligations it
	// removes on the single license item it is bound to.
	exceptions map[string][]string
	// bindings is the first-seen ordered list of distinct item/exception
	// pairs recorded by Parse and successful Apply calls.
	bindings []Binding
	// bindingSet deduplicates bindings while bindings keeps order.
	bindingSet map[Binding]struct{}
	// delivered is the set of obligation names ever returned by Obligations;
	// it is part of the auditable snapshot state.
	delivered map[string]struct{}
	// normalizedMarker records that at least one successful Normalize ran.
	normalized bool
	stats      Stats
}

// NewLicenseExceptionScope creates a scope whose exception table accepts at
// most maxExceptions names. A non-positive limit refuses every registration.
func NewLicenseExceptionScope(maxExceptions int) *LicenseExceptionScope {
	return &LicenseExceptionScope{
		maxExceptions: maxExceptions,
		exceptions:    make(map[string][]string),
		bindingSet:    make(map[Binding]struct{}),
		delivered:     make(map[string]struct{}),
	}
}

// RegisterException adds one exception and the obligations it removes. The
// name and the removal list must be non-blank and free of duplicates;
// otherwise ErrBadExpression is returned and the table is unchanged. A name
// that is already registered returns ErrDuplicateException before the budget
// is checked, and a table already at its limit returns ErrExceptionBudget.
func (s *LicenseExceptionScope) RegisterException(name string, removes []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return ErrBadExpression
	}

	cleaned := make([]string, 0, len(removes))
	seen := make(map[string]struct{}, len(removes))
	for _, removal := range removes {
		trimmed := strings.TrimSpace(removal)
		if trimmed == "" {
			return ErrBadExpression
		}
		if _, duplicate := seen[trimmed]; duplicate {
			return ErrBadExpression
		}
		seen[trimmed] = struct{}{}
		cleaned = append(cleaned, trimmed)
	}
	if len(cleaned) == 0 {
		return ErrBadExpression
	}

	// Duplicate names are reported before the budget so a full table still
	// answers a re-registration with ErrDuplicateException.
	if _, exists := s.exceptions[trimmedName]; exists {
		return ErrDuplicateException
	}
	if len(s.exceptions) >= s.maxExceptions {
		return ErrExceptionBudget
	}

	s.exceptions[trimmedName] = cleaned
	s.stats.Exceptions = len(s.exceptions)
	return nil
}

// Parse turns an expression into a term. It returns ErrEmptyTerm for a blank
// input and ErrBadExpression for unbalanced parentheses, a missing operand or
// WITH without a name. WITH binds only the license item it directly follows.
// An exception that is not registered yet is still recorded: unknown
// exceptions are rejected when the bound item is evaluated, not here.
func (s *LicenseExceptionScope) Parse(expression string) (Term, error) {
	term, withCount, err := parseExpressionString(expression)
	if err != nil {
		return Term{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Parsed++
	recordBindingsLocked(s, term)
	s.stats.ScopeHits += withCount
	return term, nil
}

// Normalize returns a structurally stable copy of the term. Normalizing twice
// yields the same term, items keep their original order and every WITH
// binding keeps its exception and its owning item.
func (s *LicenseExceptionScope) Normalize(term Term) (Term, error) {
	normalized, err := normalizeTerm(term)
	if err != nil {
		return Term{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Normalized++
	s.normalized = true
	return normalized, nil
}

// Obligations returns the obligations that remain after every bound exception
// removed what it declares, de-duplicated and sorted by name. AND branches are
// merged; OR branches keep their identity for Explain but contribute their
// obligations to the answer. An unknown exception returns ErrUnknownException
// and a removal outside the bound item returns ErrExceptionScope.
func (s *LicenseExceptionScope) Obligations(term Term) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	collected := make(map[string]struct{})
	if err := collectObligations(term, s.exceptions, collected); err != nil {
		return nil, err
	}

	names := make([]string, 0, len(collected))
	for name := range collected {
		names = append(names, name)
		s.delivered[name] = struct{}{}
	}
	sort.Strings(names)
	return names, nil
}

// Apply binds one registered exception to a single license item. The item is
// returned as a TermWith node. Removals that do not belong to that item fail
// with ErrExceptionScope and leave the term untouched. Applying an exception
// the item already carries returns the item unchanged. A combination (AND or
// OR) cannot take an exception directly: that returns ErrExceptionScope.
func (s *LicenseExceptionScope) Apply(term Term, exception string) (Term, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	exceptionName := strings.TrimSpace(exception)
	removes, registered := s.exceptions[exceptionName]
	if !registered {
		return Term{}, fmt.Errorf("%w: %q", ErrUnknownException, exceptionName)
	}

	switch term.Kind {
	case TermLicense:
		item := term.License
		if err := checkRemovalsBelong(item, removes); err != nil {
			return Term{}, err
		}
		applied := makeWithTerm(item, exceptionName)
		s.addBindingLocked(item, exceptionName)
		s.stats.Applied++
		s.stats.ScopeHits++
		return applied, nil

	case TermWith:
		if len(term.Children) != 1 || term.Children[0].Kind != TermLicense {
			return Term{}, fmt.Errorf("%w: a WITH node must bind one license item", ErrExceptionScope)
		}
		item := term.Children[0].License
		if err := checkRemovalsBelong(item, removes); err != nil {
			return Term{}, err
		}
		if term.Exception == exceptionName {
			// Idempotent repeat: return an equal copy and do not count a new
			// scope hit or a duplicate binding.
			s.stats.Applied++
			return cloneTerm(term), nil
		}
		rebound := makeWithTerm(item, exceptionName)
		s.addBindingLocked(item, exceptionName)
		s.stats.Applied++
		s.stats.ScopeHits++
		return rebound, nil

	case TermAnd, TermOr:
		return Term{}, fmt.Errorf("%w: %s combination cannot take an exception directly", ErrExceptionScope, term.Kind)

	default:
		return Term{}, fmt.Errorf("%w: unsupported term kind %q", ErrExceptionScope, term.Kind)
	}
}

// Explain renders the term for a reader: a license carrying an exception is
// written as "<item> WITH <exception> [scope <item>]" so the owning item is
// explicit, and an OR combination is written as "one of (<branch> OR ...)".
func (s *LicenseExceptionScope) Explain(term Term) string {
	return explainTerm(term)
}

// Exceptions returns the registered exception names in ascending order.
func (s *LicenseExceptionScope) Exceptions() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	names := make([]string, 0, len(s.exceptions))
	for name := range s.exceptions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Validate checks that every WITH binds an existing license item, that every
// removal belongs to that item and that no unknown exception is accepted. It
// never changes the term.
func (s *LicenseExceptionScope) Validate(term Term) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return validateTerm(term, s.exceptions)
}

// Snapshot serializes the exception table, the recorded bindings, the
// obligations handed out so far and the activity counters.
func (s *LicenseExceptionScope) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	envelope := snapshotEnvelope{
		Format:     snapshotFormatVersion,
		Exceptions: make(map[string][]string, len(s.exceptions)),
		Bindings:   make([]Binding, 0, len(s.bindings)),
		Delivered:  make([]string, 0, len(s.delivered)),
		Normalized: s.normalized,
		Stats:      s.stats,
	}
	envelope.Stats.Exceptions = len(s.exceptions)
	envelope.Stats.Bindings = len(s.bindings)

	for _, binding := range s.bindings {
		envelope.Bindings = append(envelope.Bindings, binding)
	}
	for name, removes := range s.exceptions {
		envelope.Exceptions[name] = append([]string(nil), removes...)
	}
	for name := range s.delivered {
		envelope.Delivered = append(envelope.Delivered, name)
	}
	sort.Strings(envelope.Delivered)

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode license exception snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the scope content with a snapshot. Malformed data returns
// ErrInvalidSnapshot and leaves the current content untouched. The configured
// exception limit only refuses new registrations, so a restored table may be
// larger than the limit.
func (s *LicenseExceptionScope) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshotEnvelope(&envelope); err != nil {
		return ErrInvalidSnapshot
	}

	// Build the replacement state before taking the lock so a rejected
	// snapshot can never mutate the live scope.
	exceptions := make(map[string][]string, len(envelope.Exceptions))
	for name, removes := range envelope.Exceptions {
		copied := make([]string, len(removes))
		copy(copied, removes)
		exceptions[name] = copied
	}
	bindings := make([]Binding, 0, len(envelope.Bindings))
	bindingSet := make(map[Binding]struct{}, len(envelope.Bindings))
	for _, binding := range envelope.Bindings {
		bindings = append(bindings, binding)
		bindingSet[binding] = struct{}{}
	}
	delivered := make(map[string]struct{}, len(envelope.Delivered))
	for _, name := range envelope.Delivered {
		delivered[name] = struct{}{}
	}
	stats := envelope.Stats
	stats.Exceptions = len(exceptions)
	stats.Bindings = len(bindings)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.exceptions = exceptions
	s.bindings = bindings
	s.bindingSet = bindingSet
	s.delivered = delivered
	s.normalized = envelope.Normalized
	s.stats = stats
	return nil
}

// Stats reports the audited counters of the scope.
func (s *LicenseExceptionScope) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	stats := s.stats
	stats.Exceptions = len(s.exceptions)
	stats.Bindings = len(s.bindings)
	return stats
}

// snapshotFormatVersion is the only snapshot layout accepted by Restore.
const snapshotFormatVersion = 1

// snapshotEnvelope is the serialized state of a LicenseExceptionScope.
type snapshotEnvelope struct {
	Format     int                 `json:"format"`
	Exceptions map[string][]string `json:"exceptions"`
	Bindings   []Binding           `json:"bindings"`
	Delivered  []string            `json:"delivered_obligations,omitempty"`
	Normalized bool                `json:"normalized_marker"`
	Stats      Stats               `json:"stats"`
}

func validateSnapshotEnvelope(envelope *snapshotEnvelope) error {
	if envelope.Format != snapshotFormatVersion {
		return errors.New("unsupported snapshot format")
	}
	if envelope.Exceptions == nil {
		return errors.New("snapshot missing exception table")
	}
	for name, removes := range envelope.Exceptions {
		if strings.TrimSpace(name) == "" || len(removes) == 0 {
			return errors.New("snapshot contains an invalid exception entry")
		}
		seen := make(map[string]struct{}, len(removes))
		for _, removal := range removes {
			if strings.TrimSpace(removal) == "" {
				return errors.New("snapshot contains an empty removal")
			}
			if _, duplicate := seen[removal]; duplicate {
				return errors.New("snapshot contains duplicate removals")
			}
			seen[removal] = struct{}{}
		}
	}
	for _, binding := range envelope.Bindings {
		if binding.Item == "" || binding.Exception == "" {
			return errors.New("snapshot contains an invalid binding")
		}
	}
	if envelope.Stats.Exceptions < 0 || envelope.Stats.Bindings < 0 ||
		envelope.Stats.Parsed < 0 || envelope.Stats.Normalized < 0 ||
		envelope.Stats.Applied < 0 || envelope.Stats.ScopeHits < 0 {
		return errors.New("snapshot contains negative counters")
	}
	return nil
}

func (s *LicenseExceptionScope) addBindingLocked(item, exception string) {
	key := Binding{Item: item, Exception: exception}
	if _, exists := s.bindingSet[key]; exists {
		return
	}
	s.bindingSet[key] = struct{}{}
	s.bindings = append(s.bindings, key)
	s.stats.Bindings = len(s.bindings)
}

func recordBindingsLocked(s *LicenseExceptionScope, term Term) {
	var walk func(Term)
	walk = func(node Term) {
		if node.Kind == TermWith && len(node.Children) == 1 && node.Children[0].Kind == TermLicense {
			s.addBindingLocked(node.Children[0].License, node.Exception)
		}
		for _, child := range node.Children {
			walk(child)
		}
	}
	walk(term)
}

func makeWithTerm(item, exception string) Term {
	return Term{
		Kind:      TermWith,
		Exception: exception,
		Children:  []Term{{Kind: TermLicense, License: item}},
	}
}

// --- expression parser -----------------------------------------------------

const (
	keywordAnd  = "AND"
	keywordOr   = "OR"
	keywordWith = "WITH"
)

type lexToken struct {
	text string
	pos  int
}

// tokenizeExpression splits the expression into words and parenthesis
// tokens. Unknown punctuation such as '&' is kept as a word so the parser can
// reject it as an unexpected token.
func tokenizeExpression(expression string) []lexToken {
	tokens := make([]lexToken, 0, len(expression))
	for i := 0; i < len(expression); {
		switch expression[i] {
		case ' ', '\t', '\n', '\r':
			i++
			continue
		case '(', ')':
			tokens = append(tokens, lexToken{text: string(expression[i]), pos: i})
			i++
			continue
		}
		start := i
		for i < len(expression) {
			switch expression[i] {
			case ' ', '\t', '\n', '\r', '(', ')':
				goto wordDone
			}
			i++
		}
	wordDone:
		tokens = append(tokens, lexToken{text: expression[start:i], pos: start})
	}
	return tokens
}

func isReservedWord(word string) bool {
	return word == keywordAnd || word == keywordOr || word == keywordWith
}

type expressionParser struct {
	tokens []lexToken
	pos    int
}

func (p *expressionParser) peek() *lexToken {
	if p.pos >= len(p.tokens) {
		return nil
	}
	return &p.tokens[p.pos]
}

func (p *expressionParser) take() lexToken {
	token := p.tokens[p.pos]
	p.pos++
	return token
}

func (p *expressionParser) atKeyword(keyword string) bool {
	token := p.peek()
	return token != nil && token.text == keyword
}

// parseExpressionString parses expr and returns the tree together with the
// number of TermWith nodes it contains (the number of attachment events).
func parseExpressionString(expr string) (Term, int, error) {
	if strings.TrimSpace(expr) == "" {
		return Term{}, 0, ErrEmptyTerm
	}
	tokens := tokenizeExpression(expr)
	if len(tokens) == 0 {
		return Term{}, 0, ErrEmptyTerm
	}
	parser := &expressionParser{tokens: tokens}
	term, err := parser.parseOr()
	if err != nil {
		return Term{}, 0, err
	}
	if parser.pos != len(parser.tokens) {
		return Term{}, 0, ErrBadExpression
	}
	return term, countWithNodes(term), nil
}

// parseOr handles the lowest-precedence operator and collects repeated OR
// nodes into one flat node while keeping source order.
func (p *expressionParser) parseOr() (Term, error) {
	left, err := p.parseAnd()
	if err != nil {
		return Term{}, err
	}
	for p.atKeyword(keywordOr) {
		p.take()
		right, err := p.parseAnd()
		if err != nil {
			return Term{}, err
		}
		left = joinSameKind(TermOr, left, right)
	}
	return left, nil
}

// parseAnd handles AND, which binds tighter than OR.
func (p *expressionParser) parseAnd() (Term, error) {
	left, err := p.parseFactor()
	if err != nil {
		return Term{}, err
	}
	for p.atKeyword(keywordAnd) {
		p.take()
		right, err := p.parseFactor()
		if err != nil {
			return Term{}, err
		}
		left = joinSameKind(TermAnd, left, right)
	}
	return left, nil
}

func (p *expressionParser) parseFactor() (Term, error) {
	token := p.peek()
	if token == nil {
		return Term{}, ErrBadExpression
	}
	if token.text == "(" {
		p.take()
		inner, err := p.parseOr()
		if err != nil {
			return Term{}, err
		}
		closing := p.peek()
		if closing == nil || closing.text != ")" {
			return Term{}, ErrBadExpression
		}
		p.take()
		return p.applyPostfixWith(inner)
	}
	if token.text == ")" || isReservedWord(token.text) {
		return Term{}, ErrBadExpression
	}
	license := p.take().text
	return p.applyPostfixWith(Term{Kind: TermLicense, License: license})
}

// applyPostfixWith consumes an optional "WITH <exception>" directly following
// a primary factor. For a parenthesized combination the exception is pushed
// down to the one license item adjacent to the WITH token (the rightmost
// license in source order); it never attaches to the whole combination.
func (p *expressionParser) applyPostfixWith(primary Term) (Term, error) {
	if !p.atKeyword(keywordWith) {
		return primary, nil
	}
	p.take()
	nameToken := p.peek()
	if nameToken == nil || nameToken.text == "(" || nameToken.text == ")" || isReservedWord(nameToken.text) {
		return Term{}, ErrBadExpression
	}
	exception := p.take().text
	return bindExceptionToAdjacentItem(primary, exception), nil
}

// joinSameKind collects repeated operators of one kind into a single node so
// "A AND B AND C" becomes one AND node with three source-order children.
func joinSameKind(kind string, left, right Term) Term {
	if left.Kind == kind {
		left.Children = append(left.Children, right)
		return left
	}
	return Term{Kind: kind, Children: []Term{left, right}}
}

// bindExceptionToAdjacentItem attaches exception to the single license item
// adjacent to a postfix WITH. A bare license is the item itself; a
// combination resolves to its rightmost license leaf.
func bindExceptionToAdjacentItem(primary Term, exception string) Term {
	switch primary.Kind {
	case TermLicense:
		return makeWithTerm(primary.License, exception)
	case TermAnd, TermOr:
		children := cloneTerms(primary.Children)
		if len(children) > 0 {
			last := len(children) - 1
			children[last] = bindExceptionToAdjacentItem(children[last], exception)
		}
		return Term{Kind: primary.Kind, Children: children}
	case TermWith:
		// A second WITH after a parenthesized binding targets the same
		// adjacent item; the model keeps one exception per item slot, so the
		// new binding keeps the tree well-formed on that item.
		if len(primary.Children) == 1 && primary.Children[0].Kind == TermLicense {
			return makeWithTerm(primary.Children[0].License, exception)
		}
		return cloneTerm(primary)
	default:
		return cloneTerm(primary)
	}
}

func countWithNodes(term Term) int {
	count := 0
	var walk func(Term)
	walk = func(node Term) {
		if node.Kind == TermWith {
			count++
		}
		for _, child := range node.Children {
			walk(child)
		}
	}
	walk(term)
	return count
}

func cloneTerm(node Term) Term {
	copied := Term{Kind: node.Kind, License: node.License, Exception: node.Exception}
	if len(node.Children) > 0 {
		copied.Children = make([]Term, len(node.Children))
		for i, child := range node.Children {
			copied.Children[i] = cloneTerm(child)
		}
	}
	return copied
}

func cloneTerms(children []Term) []Term {
	copied := make([]Term, len(children))
	for i, child := range children {
		copied[i] = cloneTerm(child)
	}
	return copied
}

// --- normalization ----------------------------------------------------------

// normalizeTerm returns a canonical, structurally stable copy. Nested nodes
// of the same associative operator are flattened, source order is preserved
// and every WITH binding keeps its exception and owning license item.
func normalizeTerm(term Term) (Term, error) {
	switch term.Kind {
	case TermLicense:
		if term.License == "" {
			return Term{}, ErrBadExpression
		}
		return Term{Kind: TermLicense, License: term.License}, nil

	case TermWith:
		if len(term.Children) != 1 {
			return Term{}, ErrBadExpression
		}
		child, err := normalizeTerm(term.Children[0])
		if err != nil {
			return Term{}, err
		}
		if child.Kind != TermLicense {
			return Term{}, ErrBadExpression
		}
		return Term{Kind: TermWith, Exception: term.Exception, Children: []Term{child}}, nil

	case TermAnd, TermOr:
		normalized := Term{Kind: term.Kind}
		for _, child := range term.Children {
			normalizedChild, err := normalizeTerm(child)
			if err != nil {
				return Term{}, err
			}
			if normalizedChild.Kind == term.Kind {
				normalized.Children = append(normalized.Children, normalizedChild.Children...)
			} else {
				normalized.Children = append(normalized.Children, normalizedChild)
			}
		}
		return normalized, nil

	default:
		return Term{}, fmt.Errorf("%w: unknown term kind %q", ErrBadExpression, term.Kind)
	}
}

// --- obligation evaluation -------------------------------------------------

func licenseObligationSet(item string) map[string]struct{} {
	base := licenseObligations[item]
	set := make(map[string]struct{}, len(base))
	for _, obligation := range base {
		set[obligation] = struct{}{}
	}
	return set
}

// checkRemovalsBelong rejects any removal that the bound license item does
// not carry as an existing obligation. Exceptions only narrow obligations.
func checkRemovalsBelong(item string, removes []string) error {
	base := licenseObligationSet(item)
	for _, removal := range removes {
		if _, ok := base[removal]; !ok {
			return fmt.Errorf("%w: removal %q is not an obligation of license %q", ErrExceptionScope, removal, item)
		}
	}
	return nil
}

// collectObligations walks the tree and accumulates the remaining obligations
// after every bound exception has removed its declared items. AND and OR
// both contribute all branches (OR keeps its choice identity only in
// Explain); any binding error fails the whole evaluation closed.
func collectObligations(node Term, table map[string][]string, accumulated map[string]struct{}) error {
	switch node.Kind {
	case TermLicense:
		for _, obligation := range licenseObligations[node.License] {
			accumulated[obligation] = struct{}{}
		}
		return nil

	case TermWith:
		if len(node.Children) != 1 || node.Children[0].Kind != TermLicense {
			return fmt.Errorf("%w: WITH node is not bound to a single license item", ErrBadExpression)
		}
		removes, ok := table[node.Exception]
		if !ok {
			return fmt.Errorf("%w: %q", ErrUnknownException, node.Exception)
		}
		item := node.Children[0].License
		if err := checkRemovalsBelong(item, removes); err != nil {
			return err
		}
		removed := make(map[string]struct{}, len(removes))
		for _, removal := range removes {
			removed[removal] = struct{}{}
		}
		for _, obligation := range licenseObligations[item] {
			if _, isRemoved := removed[obligation]; !isRemoved {
				accumulated[obligation] = struct{}{}
			}
		}
		return nil

	case TermAnd, TermOr:
		for _, child := range node.Children {
			if err := collectObligations(child, table, accumulated); err != nil {
				return err
			}
		}
		return nil

	default:
		return fmt.Errorf("%w: unknown term kind %q", ErrBadExpression, node.Kind)
	}
}

func validateTerm(node Term, table map[string][]string) error {
	switch node.Kind {
	case TermLicense:
		if node.License == "" {
			return fmt.Errorf("%w: license item has an empty identifier", ErrBadExpression)
		}
		return nil

	case TermWith:
		if len(node.Children) != 1 || node.Children[0].Kind != TermLicense || node.Children[0].License == "" {
			return fmt.Errorf("%w: WITH node is not bound to an existing license item", ErrBadExpression)
		}
		removes, ok := table[node.Exception]
		if !ok {
			return fmt.Errorf("%w: %q", ErrUnknownException, node.Exception)
		}
		return checkRemovalsBelong(node.Children[0].License, removes)

	case TermAnd, TermOr:
		for _, child := range node.Children {
			if err := validateTerm(child, table); err != nil {
				return err
			}
		}
		return nil

	default:
		return fmt.Errorf("%w: unknown term kind %q", ErrBadExpression, node.Kind)
	}
}

// --- rendering -------------------------------------------------------------

func explainTerm(node Term) string {
	switch node.Kind {
	case TermLicense:
		return node.License

	case TermWith:
		item := ""
		if len(node.Children) == 1 && node.Children[0].Kind == TermLicense {
			item = node.Children[0].License
		}
		return fmt.Sprintf("%s WITH %s [scope %s]", item, node.Exception, item)

	case TermAnd:
		parts := make([]string, 0, len(node.Children))
		for _, child := range node.Children {
			parts = append(parts, explainTerm(child))
		}
		return strings.Join(parts, " AND ")

	case TermOr:
		parts := make([]string, 0, len(node.Children))
		for _, child := range node.Children {
			parts = append(parts, explainTerm(child))
		}
		return "one of (" + strings.Join(parts, " OR ") + ")"

	default:
		return ""
	}
}
