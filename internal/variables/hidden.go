package variables

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// Hidden holds the private values the program knows. it only grows: a value that was private once stays hidden until the
// program ends, in every conversation and in every copy of a snapshot taken before.
type Hidden struct {
	lock    sync.RWMutex
	entries []Entry
	known   map[Entry]bool
	version int
}

// add hides more values at once.
func (h *Hidden) add(entries []Entry) {
	h.lock.Lock()
	defer h.lock.Unlock()
	for _, entry := range entries {
		entry.Description = ""
		if h.known[entry] {
			continue
		}
		if h.known == nil {
			h.known = map[Entry]bool{}
		}
		h.known[entry] = true
		h.entries = append(h.entries, entry)
		h.version++
	}
}

// read returns the hidden values with a number that changes when there are more.
func (h *Hidden) read() ([]Entry, int) {
	h.lock.RLock()
	defer h.lock.RUnlock()
	return h.entries[:len(h.entries):len(h.entries)], h.version
}

func (h *Hidden) all() []Entry {
	entries, _ := h.read()
	return entries
}

// matcher finds private values in a text, longer ones first.
type matcher struct {
	version  int
	replacer *strings.Replacer
	names    map[string]bool
	pairs    []Entry
}

// doubleQuoted writes a value as a shell takes it between double quotes, which older saved commands do.
var doubleQuoted = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`")

// newMatcher looks for each value as it is and in the forms wraith writes it in. the first name of a value counts.
func newMatcher(entries []Entry, version int) *matcher {
	m := &matcher{version: version, names: map[string]bool{}}
	seen := map[string]bool{}
	for _, entry := range entries {
		m.names[entry.Name] = true
		encoded, _ := json.Marshal(entry.Value)
		for _, value := range []string{entry.Value, string(encoded[1 : len(encoded)-1]), url.QueryEscape(entry.Value), url.PathEscape(entry.Value), strings.ReplaceAll(entry.Value, "'", "'\\''"), doubleQuoted.Replace(entry.Value)} {
			if value != "" && !seen[value] {
				seen[value] = true
				m.pairs = append(m.pairs, Entry{Name: entry.Name, Value: value})
			}
		}
	}

	slices.SortStableFunc(m.pairs, func(a, b Entry) int { return len(b.Value) - len(a.Value) })
	replacements := make([]string, 0, len(m.pairs)*2)
	for _, entry := range m.pairs {
		replacements = append(replacements, entry.Value, "wraith::"+entry.Name)
	}
	m.replacer = strings.NewReplacer(replacements...)
	return m
}
