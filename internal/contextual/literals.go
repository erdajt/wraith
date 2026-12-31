package contextual

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/erdajt/wraith/internal/session"
)

// literal finds what a compaction keeps word for word. a path is its group and starts where a word does. one without a
// root has an ending such as .go, a leading ./ or a host with its port, which tells it from words like pass/fail.
var literal = regexp.MustCompile("`[^`\\n]{1,1000}`" +
	`|wraith::[A-Z_][A-Z0-9_]*[\w./\\:@%+?=&#~-]*` +
	`|[A-Za-z][A-Za-z0-9+.-]*://[^\s<>]+` +
	`|(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?::[0-9]+)?(?:/[\w./@%+-]*)?` +
	`|\b[A-Z][A-Z0-9]+(?:-[0-9]+)+\b` +
	"|(?:^|[\\s\"'`" + `(\[{=:,;|>])(` +
	`(?:~?/|[A-Za-z]:[\\/])[\w./\\:@%+-]+` +
	`|(?:\.\.?/[\w./@%+-]+` +
	`|[A-Za-z][\w.-]*:[0-9]+/[\w./@%+-]*[A-Za-z][\w./@%+-]*` +
	`|[\w.@%+$-]+/[\w./@%+-]*\.[A-Za-z][\w./@%+-]*` +
	`|[\w.@%+$-]*\.[A-Za-z][\w.@%+-]*/[\w./@%+-]*[A-Za-z][\w./@%+-]*)(?::[0-9]+){0,2})`)

var (
	// matched is the place a search names before a line it found, and nearby the path before a line around it. the word a
	// line starts with may touch its number.
	matched = regexp.MustCompile(`^(.+?:[0-9]+(?::[0-9]+)?):`)
	nearby  = regexp.MustCompile(`^(?:(.+?)-[0-9]+-|(.+?\.[A-Za-z]\w*)-[0-9]+-(?:[A-Za-z_]+|//))$`)
	letter  = regexp.MustCompile(`[A-Za-z]`)
)

// literals returns the exact values in a message: in its text and in the arguments of its call.
func literals(m session.Message) []string {
	text, call := m.Content, m.Call
	if m.Role != "assistant" {
		return literalsOf(text)
	}
	if call == nil {
		text, call = Lift(text)
	}
	found := literalsOf(text)
	if call == nil {
		return found
	}

	decoder := json.NewDecoder(strings.NewReader(string(call.Arguments)))
	for {
		token, err := decoder.Token()
		if err != nil {
			return found
		}
		if value, ok := token.(string); ok {
			found = append(found, literalsOf(value)...)
		}
	}
}

// literalsOf returns the exact values in a text, in their order.
func literalsOf(text string) []string {
	var found []string
	for _, at := range literal.FindAllStringSubmatchIndex(text, -1) {
		if at[2] < 0 {
			found = append(found, text[at[0]:at[1]])
			continue
		}
		first := at[2] == 0 || text[at[2]-1] == '\n'
		last := at[3] == len(text) || text[at[3]] == '\n' || text[at[3]] == '\r'
		if path := place(text[at[2]:at[3]], first && !last); path != "" {
			found = append(found, path)
		}
	}
	return found
}

// place is a path without what stood right behind it: the line a search printed, or the end of a sentence. heads says
// that it opens a line that goes on after it. without a letter it is no path.
func place(path string, heads bool) string {
	if at := matched.FindStringSubmatch(path); at != nil {
		path = at[1]
	} else if at := nearby.FindStringSubmatch(path); at != nil && (at[1] != "" || heads) {
		path = at[1] + at[2]
	}
	path = strings.TrimRight(path, ":")
	if strings.HasSuffix(path, ".") && !strings.HasSuffix(path, "..") && !strings.HasSuffix(path, "/.") {
		path = path[:len(path)-1]
	}
	if !letter.MatchString(path) {
		return ""
	}
	return path
}
