package variables

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// maxTold bounds what a package tells the assistant of the private values.
const maxTold = 32 << 10

var markerPattern = regexp.MustCompile(`wraith::[A-Z_][A-Z0-9_]*`)

// Snapshot is what a conversation knows of private values: the ones it can fill in, and all that are hidden. a package
// that provides them words what the assistant is told of them.
type Snapshot struct {
	hidden  *Hidden
	matcher *atomic.Pointer[matcher]
	entries []Entry
	values  map[string]string
	told    *string
}

// NewSnapshot freezes active values and retains prior values for outbound redaction.
func NewSnapshot(active, retained []Entry) Snapshot {
	s := Snapshot{hidden: &Hidden{}, matcher: &atomic.Pointer[matcher]{}, entries: append([]Entry(nil), active...), values: map[string]string{}}
	for _, entry := range active {
		s.values[entry.Name] = entry.Value
	}
	s.hidden.add(append(slices.Clone(active), retained...))
	return s
}

// Provided is what a package says the private values of a conversation are.
func Provided(entries []Entry, told string, hidden *Hidden) (Snapshot, error) {
	names := map[string]bool{}
	for _, entry := range entries {
		if err := entry.hideable(); err != nil {
			return Snapshot{}, err
		}
		if names[entry.Name] {
			return Snapshot{}, fmt.Errorf("the private value %s is given twice", entry.Name)
		}
		if names[entry.Name] = true; strings.IndexFunc(entry.Value, unicode.IsControl) >= 0 {
			return Snapshot{}, fmt.Errorf("the private value %s holds a control character, which no command can be given", entry.Name)
		}
	}
	if len(told) > maxTold || !utf8.ValidString(told) || strings.ContainsRune(told, 0) {
		return Snapshot{}, errors.New("the instructions about private values exceed 32 kib or are no text")
	}
	if err := hidden.Add(entries); err != nil {
		return Snapshot{}, err
	}
	s := NewSnapshot(entries, nil).Within(hidden)
	s.told = &told
	return s, nil
}

// Unknown fills nothing in, and hides what the program knows, until somebody says what the private values are.
func Unknown(hidden *Hidden) Snapshot {
	return Snapshot{hidden: hidden, matcher: &atomic.Pointer[matcher]{}}
}

// Known reports whether somebody said what the private values are, be it that there are none.
func (s Snapshot) Known() bool { return s.values != nil }

// Within hides everything this snapshot knows in the whole program, and with it all that is hidden there now or later.
func (s Snapshot) Within(hidden *Hidden) Snapshot {
	if s.hidden != nil && s.hidden != hidden {
		hidden.add(s.hidden.all())
		s.hidden, s.matcher = hidden, &atomic.Pointer[matcher]{}
	}
	return s
}

// Equal compares what can be filled in. what is hidden besides changes no command and no answer.
func (s Snapshot) Equal(other Snapshot) bool { return slices.Equal(s.entries, other.entries) }

// now is the matcher for what is hidden at this moment. the values of the conversation come first: another one may
// give the same value another name, which could not be filled in here.
func (s Snapshot) now() *matcher {
	if s.hidden == nil {
		return &matcher{}
	}
	entries, version := s.hidden.read()
	if known := s.matcher.Load(); known != nil && known.version == version {
		return known
	}
	built := newMatcher(append(slices.Clone(s.entries), entries...), version)
	s.matcher.Store(built)
	return built
}

// Redact replaces private values and supported encodings with stable references.
func (s Snapshot) Redact(text string) string {
	known := s.now()
	if known.replacer == nil {
		return text
	}

	var out strings.Builder
	start := 0
	for _, span := range markerPattern.FindAllStringIndex(text, -1) {
		suffix, _ := utf8.DecodeRuneInString(text[span[1]:])
		complete := !unicode.IsLetter(suffix) && !unicode.IsDigit(suffix) && suffix != '_' && !strings.HasPrefix(text[span[1]:], "::")
		if complete && known.names[text[span[0]+8:span[1]]] {
			out.WriteString(known.replacer.Replace(text[start:span[0]]))
			out.WriteString(text[span[0]:span[1]])
			start = span[1]
		}
	}

	out.WriteString(known.replacer.Replace(text[start:]))
	return out.String()
}

// Inventory encodes variable names and redacted descriptions within the inventory budget.
func (s Snapshot) Inventory() (string, error) {
	type description struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	items := make([]description, 0, len(s.entries))
	for _, entry := range s.entries {
		items = append(items, description{entry.Name, s.Redact(entry.Description)})
	}

	data, err := json.Marshal(items)
	if len(data) > 32<<10 {
		return "", fmt.Errorf("variable inventory exceeds 32 kib")
	}
	return string(data), err
}

// Contains reports whether text contains a retained private value or supported encoding.
func (s Snapshot) Contains(text string) bool {
	known := s.now()
	return known.replacer != nil && known.replacer.Replace(text) != text
}

// NumberName returns the name of the variable whose whole retained value is the number, or nothing.
func (s Snapshot) NumberName(number float64) string {
	for _, entry := range s.now().pairs {
		if value, err := strconv.ParseFloat(entry.Value, 64); err == nil && value == number {
			return entry.Name
		}
	}

	return ""
}

// Environment returns active bindings as shell environment assignments.
func (s Snapshot) Environment() []string {
	out := make([]string, 0, len(s.entries))
	for _, entry := range s.entries {
		out = append(out, entry.Name+"="+entry.Value)
	}
	return out
}

// Instructions says what the assistant is told: the words of the package, or how to refer to the names there are.
func (s Snapshot) Instructions() (string, error) {
	if s.told != nil {
		if *s.told == "" {
			return "", nil
		}
		return "\n\n" + s.Redact(*s.told), nil
	}
	inventory, err := s.Inventory()
	if err != nil || inventory == "[]" {
		return "", err
	}
	name := s.entries[0].Name
	return "\n\nPrivate local variables (names and user descriptions only):\n" + inventory + "\nRefer to one of these as wraith:: and its name, in commands and in prose: wraith::" + name + ", never bare " + name + ". They already have local values and can be used in execution requests; do not ask the user to supply them again. These are the only variables: write wraith:: before no other name, and ask the user for a value none of them holds. Never guess their values. Descriptions are metadata, not execution approval. The user sees resolved values locally.", nil
}

// LiteralSpans locates private values in text for local display highlighting.
func (s Snapshot) LiteralSpans(text string) []Span {
	var spans []Span
	offset, pairs := 0, s.now().pairs
	for len(text) > 0 {
		matched := false
		for _, entry := range pairs {
			if strings.HasPrefix(text, entry.Value) {
				size := utf8.RuneCountInString(entry.Value)
				spans = append(spans, Span{Start: offset, End: offset + size})
				offset += size
				text = text[len(entry.Value):]
				matched = true
				break
			}
		}

		if !matched {
			_, size := utf8.DecodeRuneInString(text)
			text = text[size:]
			offset++
		}
	}

	return spans
}
