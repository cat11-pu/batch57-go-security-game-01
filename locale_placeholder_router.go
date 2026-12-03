package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrTemplateInvalid reports an empty template or one whose placeholder
	// syntax cannot be parsed.
	ErrTemplateInvalid = errors.New("LPR_TEMPLATE_INVALID")
	// ErrPlaceholderUnknown reports a placeholder that is not a named
	// placeholder, including positional writes such as {0}.
	ErrPlaceholderUnknown = errors.New("LPR_PLACEHOLDER_UNKNOWN")
	// ErrArgMissing reports a declared placeholder that the caller did not
	// supply.
	ErrArgMissing = errors.New("LPR_ARG_MISSING")
	// ErrArgExtra reports an argument name that the template does not
	// declare.
	ErrArgExtra = errors.New("LPR_ARG_EXTRA")
	// ErrUnbalancedBrace reports a brace that is neither a paired escape nor
	// part of a well-formed placeholder.
	ErrUnbalancedBrace = errors.New("LPR_UNBALANCED_BRACE")
	// ErrKeyMissing reports an entry that is unknown or not compiled yet.
	ErrKeyMissing = errors.New("LPR_KEY_MISSING")
	// ErrNumberFormat reports decimal and grouping separators that are not
	// single, distinct characters.
	ErrNumberFormat = errors.New("LPR_NUMBER_FORMAT")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("LPR_INVALID_SNAPSHOT")
)

// Stats summarizes the entries held by one router.
type Stats struct {
	Tags     int
	Entries  int
	Compiled int
	Renders  int
}

const snapshotVersion = 1

type numberFormat struct {
	decimal string
	group   string
}

type escapePair struct {
	raw     string
	literal string
	offset  int
}

type templateNode struct {
	literal     string
	placeholder string
}

type compiledTemplate struct {
	nodes   []templateNode
	names   []string
	escapes []escapePair
}

type localeEntry struct {
	template string
	plan     *compiledTemplate
	renders  int64
}

type localeTag struct {
	entries map[string]*localeEntry
}

type snapshotNumberFormat struct {
	Decimal string `json:"decimal"`
	Group   string `json:"group"`
}

type snapshotEscape struct {
	Raw     string `json:"raw"`
	Literal string `json:"literal"`
	Offset  int    `json:"offset"`
}

type snapshotEntry struct {
	Template string           `json:"template"`
	Compiled bool             `json:"compiled"`
	Renders  int64            `json:"renders"`
	Names    []string         `json:"names"`
	Escapes  []snapshotEscape `json:"escapes"`
}

type snapshotDocument struct {
	Version int                                 `json:"version"`
	Formats map[string]snapshotNumberFormat     `json:"formats"`
	Tags    map[string]map[string]snapshotEntry `json:"tags"`
}

// LocalePlaceholderRouter keeps localized templates and their compiled
// named placeholders. The zero value is ready to use.
type LocalePlaceholderRouter struct {
	mu      sync.RWMutex
	tags    map[string]*localeTag
	formats map[string]numberFormat
}

// Register stores a template for a language and key. Replacing an existing
// template keeps the render count but clears its compiled plan.
func (r *LocalePlaceholderRouter) Register(tag string, key string, template string) error {
	if template == "" {
		return ErrTemplateInvalid
	}
	if err := validateBraces(template); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.tags == nil {
		r.tags = make(map[string]*localeTag)
	}
	tagState := r.tags[tag]
	if tagState == nil {
		tagState = &localeTag{entries: make(map[string]*localeEntry)}
		r.tags[tag] = tagState
	}
	entry := tagState.entries[key]
	if entry == nil {
		entry = &localeEntry{}
		tagState.entries[key] = entry
	}
	entry.template = template
	entry.plan = nil
	return nil
}

// Compile parses the registered template and atomically replaces its plan.
// A failed parse leaves the previous compiled plan available.
func (r *LocalePlaceholderRouter) Compile(tag string, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry := r.entryLocked(tag, key)
	if entry == nil {
		return ErrKeyMissing
	}
	plan, err := compileTemplate(entry.template)
	if err != nil {
		return err
	}
	entry.plan = plan
	return nil
}

// Render binds arguments by placeholder name and returns the complete text.
// Argument names must match the declared set exactly.
func (r *LocalePlaceholderRouter) Render(tag string, key string, args map[string]string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry := r.entryLocked(tag, key)
	if entry == nil || entry.plan == nil {
		return "", ErrKeyMissing
	}
	plan := entry.plan

	if missing := sortedMissingNames(plan.names, args); len(missing) > 0 {
		return "", ErrArgMissing
	}
	if extra := sortedExtraNames(plan.names, args); len(extra) > 0 {
		return "", ErrArgExtra
	}

	format, hasFormat := r.formats[tag]
	var output strings.Builder
	boundValues := make(map[string]string, len(plan.names))
	for _, name := range plan.names {
		boundValues[name] = formatBoundValue(args[name], format, hasFormat)
	}
	for _, node := range plan.nodes {
		if node.placeholder == "" {
			output.WriteString(node.literal)
			continue
		}
		output.WriteString(boundValues[node.placeholder])
	}

	entry.renders++
	return output.String(), nil
}

// Placeholders returns deduplicated declaration names in first-appearance
// order.
func (r *LocalePlaceholderRouter) Placeholders(tag string, key string) ([]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry := r.entryLocked(tag, key)
	if entry == nil || entry.plan == nil {
		return nil, ErrKeyMissing
	}
	names := make([]string, len(entry.plan.names))
	copy(names, entry.plan.names)
	return names, nil
}

// MissingArgs returns declared names absent from args in lexical order.
func (r *LocalePlaceholderRouter) MissingArgs(tag string, key string, args map[string]string) ([]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry := r.entryLocked(tag, key)
	if entry == nil || entry.plan == nil {
		return nil, ErrKeyMissing
	}
	return sortedMissingNames(entry.plan.names, args), nil
}

// ExtraArgs returns argument names not declared by the entry in lexical
// order.
func (r *LocalePlaceholderRouter) ExtraArgs(tag string, key string, args map[string]string) ([]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry := r.entryLocked(tag, key)
	if entry == nil || entry.plan == nil {
		return nil, ErrKeyMissing
	}
	return sortedExtraNames(entry.plan.names, args), nil
}

// SetNumberFormat configures the numeric separators for one language.
// Rejected configuration leaves the previous format unchanged.
func (r *LocalePlaceholderRouter) SetNumberFormat(tag string, decimal string, group string) error {
	if !validNumberFormat(decimal, group) {
		return ErrNumberFormat
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.formats == nil {
		r.formats = make(map[string]numberFormat)
	}
	r.formats[tag] = numberFormat{decimal: decimal, group: group}
	return nil
}

// Unregister removes one key. An empty key removes all entries for the tag.
// Language number formats are configuration and remain stored.
func (r *LocalePlaceholderRouter) Unregister(tag string, key string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	tagState := r.tags[tag]
	if tagState == nil {
		return
	}
	if key == "" {
		delete(r.tags, tag)
		return
	}
	delete(tagState.entries, key)
	if len(tagState.entries) == 0 {
		delete(r.tags, tag)
	}
}

// Keys returns the registered keys for one language in lexical order.
func (r *LocalePlaceholderRouter) Keys(tag string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	tagState := r.tags[tag]
	if tagState == nil {
		return nil
	}
	keys := make([]string, 0, len(tagState.entries))
	for key := range tagState.entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Stats returns counts for tags, entries, compiled entries and renders.
func (r *LocalePlaceholderRouter) Stats() Stats {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var stats Stats
	for _, tagState := range r.tags {
		stats.Tags++
		for _, entry := range tagState.entries {
			stats.Entries++
			if entry.plan != nil {
				stats.Compiled++
			}
			stats.Renders += int(entry.renders)
		}
	}
	return stats
}

// Snapshot serializes templates, declarations, escape pairs, formats and
// render counts.
func (r *LocalePlaceholderRouter) Snapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	document := snapshotDocument{
		Version: snapshotVersion,
		Formats: make(map[string]snapshotNumberFormat, len(r.formats)),
		Tags:    make(map[string]map[string]snapshotEntry, len(r.tags)),
	}
	for tag, format := range r.formats {
		document.Formats[tag] = snapshotNumberFormat{Decimal: format.decimal, Group: format.group}
	}
	for tag, tagState := range r.tags {
		entries := make(map[string]snapshotEntry, len(tagState.entries))
		for key, entry := range tagState.entries {
			entryDTO := snapshotEntry{
				Template: entry.template,
				Renders:  entry.renders,
				Names:    make([]string, 0),
				Escapes:  make([]snapshotEscape, 0),
			}
			if entry.plan != nil {
				entryDTO.Compiled = true
				entryDTO.Names = make([]string, len(entry.plan.names))
				copy(entryDTO.Names, entry.plan.names)
				entryDTO.Escapes = make([]snapshotEscape, 0, len(entry.plan.escapes))
				for _, escape := range entry.plan.escapes {
					entryDTO.Escapes = append(entryDTO.Escapes, snapshotEscape{
						Raw:     escape.raw,
						Literal: escape.literal,
						Offset:  escape.offset,
					})
				}
			}
			entries[key] = entryDTO
		}
		document.Tags[tag] = entries
	}
	return json.Marshal(document)
}

// Restore replaces the router state after fully validating the snapshot.
// Invalid snapshots leave the current state untouched.
func (r *LocalePlaceholderRouter) Restore(data []byte) error {
	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return ErrInvalidSnapshot
	}
	if document.Version != snapshotVersion || document.Tags == nil {
		return ErrInvalidSnapshot
	}

	formats := make(map[string]numberFormat, len(document.Formats))
	for tag, format := range document.Formats {
		if !validNumberFormat(format.Decimal, format.Group) {
			return ErrInvalidSnapshot
		}
		formats[tag] = numberFormat{decimal: format.Decimal, group: format.Group}
	}

	tags := make(map[string]*localeTag, len(document.Tags))
	for tag, entriesDTO := range document.Tags {
		if entriesDTO == nil {
			return ErrInvalidSnapshot
		}
		tagState := &localeTag{entries: make(map[string]*localeEntry, len(entriesDTO))}
		for key, entryDTO := range entriesDTO {
			if entryDTO.Template == "" || entryDTO.Renders < 0 {
				return ErrInvalidSnapshot
			}
			if err := validateBraces(entryDTO.Template); err != nil {
				return ErrInvalidSnapshot
			}

			entry := &localeEntry{template: entryDTO.Template, renders: entryDTO.Renders}
			if entryDTO.Compiled {
				plan, err := compileTemplate(entryDTO.Template)
				if err != nil {
					return ErrInvalidSnapshot
				}
				if !sameStringSlice(plan.names, entryDTO.Names) || !sameEscapePairs(plan.escapes, entryDTO.Escapes) {
					return ErrInvalidSnapshot
				}
				entry.plan = plan
			} else if len(entryDTO.Names) != 0 || len(entryDTO.Escapes) != 0 {
				return ErrInvalidSnapshot
			}
			tagState.entries[key] = entry
		}
		tags[tag] = tagState
	}

	r.mu.Lock()
	r.tags = tags
	r.formats = formats
	r.mu.Unlock()
	return nil
}

func (r *LocalePlaceholderRouter) entryLocked(tag string, key string) *localeEntry {
	tagState := r.tags[tag]
	if tagState == nil {
		return nil
	}
	return tagState.entries[key]
}

func validateBraces(template string) error {
	for i := 0; i < len(template); {
		switch template[i] {
		case '{':
			if i+1 < len(template) && template[i+1] == '{' {
				i += 2
				continue
			}
			end := i + 1
			for end < len(template) && template[end] != '}' {
				if template[end] == '{' {
					return ErrUnbalancedBrace
				}
				end++
			}
			if end == len(template) {
				return ErrUnbalancedBrace
			}
			i = end + 1
		case '}':
			if i+1 < len(template) && template[i+1] == '}' {
				i += 2
				continue
			}
			return ErrUnbalancedBrace
		default:
			i++
		}
	}
	return nil
}

func compileTemplate(template string) (*compiledTemplate, error) {
	if err := validateBraces(template); err != nil {
		return nil, err
	}

	plan := &compiledTemplate{}
	seen := make(map[string]struct{})
	textStart := 0
	flushText := func(end int) {
		if end > textStart {
			plan.nodes = append(plan.nodes, templateNode{literal: template[textStart:end]})
		}
	}

	for i := 0; i < len(template); {
		if template[i] != '{' && template[i] != '}' {
			i++
			continue
		}

		if template[i] == '{' && i+1 < len(template) && template[i+1] == '{' {
			flushText(i)
			plan.escapes = append(plan.escapes, escapePair{raw: "{{", literal: "{", offset: i})
			plan.nodes = append(plan.nodes, templateNode{literal: "{"})
			i += 2
			textStart = i
			continue
		}
		if template[i] == '}' && i+1 < len(template) && template[i+1] == '}' {
			flushText(i)
			plan.escapes = append(plan.escapes, escapePair{raw: "}}", literal: "}", offset: i})
			plan.nodes = append(plan.nodes, templateNode{literal: "}"})
			i += 2
			textStart = i
			continue
		}
		if template[i] == '}' {
			return nil, ErrUnbalancedBrace
		}

		closingOffset := strings.IndexByte(template[i+1:], '}')
		if closingOffset < 0 {
			return nil, ErrUnbalancedBrace
		}
		end := i + 1 + closingOffset
		name := template[i+1 : end]
		flushText(i)

		if name == "" {
			return nil, ErrTemplateInvalid
		}
		if isASCIIDigits(name) {
			return nil, ErrPlaceholderUnknown
		}
		if !isValidPlaceholderName(name) {
			return nil, ErrTemplateInvalid
		}

		plan.nodes = append(plan.nodes, templateNode{placeholder: name})
		if _, exists := seen[name]; !exists {
			seen[name] = struct{}{}
			plan.names = append(plan.names, name)
		}
		i = end + 1
		textStart = i
	}
	flushText(len(template))

	return plan, nil
}

func isValidPlaceholderName(name string) bool {
	for i := 0; i < len(name); i++ {
		character := name[i]
		if i == 0 {
			if character != '_' && !isASCIILetter(character) {
				return false
			}
			continue
		}
		if character != '_' && !isASCIILetter(character) && !isASCIIDigit(character) {
			return false
		}
	}
	return true
}

func isASCIILetter(character byte) bool {
	return (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
}

func isASCIIDigit(character byte) bool {
	return character >= '0' && character <= '9'
}

func isASCIIDigits(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		if !isASCIIDigit(value[i]) {
			return false
		}
	}
	return true
}

func validNumberFormat(decimal string, group string) bool {
	return len(decimal) == 1 && len(group) == 1 && decimal != group
}

func sortedMissingNames(names []string, args map[string]string) []string {
	missing := make([]string, 0)
	for _, name := range names {
		if _, supplied := args[name]; !supplied {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	return missing
}

func sortedExtraNames(names []string, args map[string]string) []string {
	declared := make(map[string]struct{}, len(names))
	for _, name := range names {
		declared[name] = struct{}{}
	}
	extra := make([]string, 0)
	for name := range args {
		if _, exists := declared[name]; !exists {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	return extra
}

func formatBoundValue(value string, format numberFormat, hasFormat bool) string {
	if !hasFormat {
		return value
	}
	if formatted, ok := formatNumericValue(value, format); ok {
		return formatted
	}
	return value
}

func formatNumericValue(value string, format numberFormat) (string, bool) {
	if value == "" {
		return value, false
	}

	sign := ""
	body := value
	if body[0] == '-' || body[0] == '+' {
		sign = body[:1]
		body = body[1:]
	}
	if body == "" {
		return value, false
	}

	integerPart := body
	fractionPart := ""
	if decimalIndex := strings.IndexByte(body, '.'); decimalIndex >= 0 {
		integerPart = body[:decimalIndex]
		fractionPart = body[decimalIndex+1:]
		if strings.IndexByte(fractionPart, '.') >= 0 {
			return value, false
		}
	}
	if !isASCIIDigits(integerPart) || (fractionPart != "" && !isASCIIDigits(fractionPart)) {
		return value, false
	}

	var builder strings.Builder
	builder.WriteString(sign)
	for i := 0; i < len(integerPart); i++ {
		if i > 0 && (len(integerPart)-i)%3 == 0 {
			builder.WriteString(format.group)
		}
		builder.WriteByte(integerPart[i])
	}
	if fractionPart != "" {
		builder.WriteString(format.decimal)
		builder.WriteString(fractionPart)
	}
	return builder.String(), true
}

func sameStringSlice(expected []string, actual []string) bool {
	if len(expected) != len(actual) {
		return false
	}
	for i := range expected {
		if expected[i] != actual[i] {
			return false
		}
	}
	return true
}

func sameEscapePairs(expected []escapePair, actual []snapshotEscape) bool {
	if len(expected) != len(actual) {
		return false
	}
	for i := range expected {
		if expected[i].raw != actual[i].Raw ||
			expected[i].literal != actual[i].Literal ||
			expected[i].offset != actual[i].Offset {
			return false
		}
	}
	return true
}
