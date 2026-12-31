package variables

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

// Hidden holds the private values the program knows. it only grows: a value that was private once stays hidden until
// the program ends, in every conversation and in every copy of a snapshot taken before.
type Hidden struct {
	lock    sync.RWMutex
	entries []Entry
	known   map[Entry]bool
	version int
}

const (
	maxHidden = 10000
	maxValue  = 16 << 10
)

// Add hides texts somebody else knows, each behind the name it is shown under.
func (h *Hidden) Add(entries []Entry) error {
	for _, entry := range entries {
		if err := entry.hideable(); err != nil {
			return err
		}
	}
	h.lock.Lock()
	defer h.lock.Unlock()
	more := map[Entry]bool{}
	for _, entry := range entries {
		if entry.Description = ""; !h.known[entry] {
			more[entry] = true
		}
	}
	if len(h.entries)+len(more) > maxHidden {
		return fmt.Errorf("private values exceed %d", maxHidden)
	}
	h.put(entries)
	return nil
}

// hideable reports why an entry somebody else made cannot be hidden. nothing is said of it before its name is known to
// be one: it may be the value.
func (e Entry) hideable() error {
	switch {
	case !namePattern.MatchString(e.Name):
		return errors.New("the name of a private value is up to 64 capital letters, digits and underscores and starts with no digit")
	case e.Value == "" || len(e.Value) > maxValue || !utf8.ValidString(e.Value) || strings.ContainsRune(e.Value, 0) || strings.Contains(e.Value, "wraith::"):
		return fmt.Errorf("the private value %s is empty, longer than 16 kib, holds a reference or is no text", e.Name)
	}
	return nil
}

// add hides more values at once.
func (h *Hidden) add(entries []Entry) {
	h.lock.Lock()
	defer h.lock.Unlock()
	h.put(entries)
}

// put hides more values while the lock is held.
func (h *Hidden) put(entries []Entry) {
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
		lines := strings.ReplaceAll(entry.Value, "\r\n", "\n")
		for _, value := range []string{entry.Value, lines, strings.ReplaceAll(lines, "\n", "\r\n"), string(encoded[1 : len(encoded)-1]), url.QueryEscape(entry.Value), url.PathEscape(entry.Value), strings.ReplaceAll(entry.Value, "'", "'\\''"), doubleQuoted.Replace(entry.Value)} {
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
