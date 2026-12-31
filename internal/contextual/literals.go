package contextual

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/erdajt/wraith/internal/session"
)

// inPath is what a path holds behind its first part, and variable a first part the shell fills in.
const (
	inPath   = `[\w./:@%+-]`
	variable = `\$(?:[A-Za-z_]\w*|\{\w+\})/`
)

// literal finds what a compaction keeps word for word. the first group is a word in bold, which is read by itself. a
// path is one of the others and starts where a word does. one without a root has an ending such as .go, a reference, a
// leading ./ or variable, or a host with its port, which tells it from words like pass/fail.
var literal = regexp.MustCompile("`[^`\\n]{1,1000}`" +
	`|wraith::[A-Z_][A-Z0-9_]*[\w./\\:@%+?=&#~-]*` +
	`|[A-Za-z][A-Za-z0-9+.-]*://[^\s<>]+` +
	`|(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?::[0-9]+)?(?:/(?:` + inPath + `*[\w/])?)?` +
	`|\b[A-Z][A-Z0-9]+(?:-[0-9]+)+\b` +
	"|(?:^|[\\s\"'`“‘" + `(\[{=:,;|>!@])(?:` +
	`\*\*([^\s*]*[^\s*/])\*\*` +
	`|(?:-[A-Za-z])?((?:~?/|[A-Za-z]:[\\/])[\w./\\:@%+-]+)` +
	`|((?:\.\.?/|` + variable + `)` + inPath + `+` +
	`|[A-Za-z][\w.-]*:[0-9]+/` + inPath + `*[A-Za-z]` + inPath + `*` +
	`|[\w.@%+-]+/` + inPath + `*(?:\.[A-Za-z]|wraith::)` + inPath + `*` +
	`|[\w.@%+-]*\.[A-Za-z][\w.@%+-]*/` + inPath + `*[A-Za-z]` + inPath + `*))`)

var (
	// matched is the file and the place a search names before a line it found, and nearby the file before a line around
	// it. the word a line starts with may touch its number.
	matched = regexp.MustCompile(`^(.+?)((?::[0-9]+){1,2})(?::|$)`)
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

// literalsOf returns the exact values in a text, in their order. a path loses what stood right behind it: the line a
// search printed, or the end of a sentence. without a letter it is none.
func literalsOf(text string) []string {
	var found []string
	searched, doubted := map[string]bool{}, map[int]string{}
	for _, at := range literal.FindAllStringSubmatchIndex(text, -1) {
		if at[2] >= 0 {
			found = append(found, literalsOf(text[at[2]:at[3]])...)
			continue
		}
		start, end := max(at[4], at[6]), max(at[5], at[7])
		if start < 0 {
			found = append(found, text[at[0]:at[1]])
			continue
		}

		path := strings.TrimRight(text[start:end], ":")
		end = start + len(path)
		if place := matched.FindStringSubmatch(path); place != nil {
			path, searched[place[1]] = place[1]+place[2], true
		} else if near := nearby.FindStringSubmatch(path); near != nil {
			file := near[1] + near[2]
			opens := start == 0 || text[start-1] == '\n'
			goesOn := end < len(text) && text[end] != '\n' && text[end] != '\r'
			if near[1] != "" || opens && goesOn {
				path, searched[file] = file, true
			} else {
				doubted[len(found)] = file
			}
		}

		if strings.HasSuffix(path, ".") && !strings.HasSuffix(path, "..") && !strings.HasSuffix(path, "/.") {
			path = path[:len(path)-1]
		}
		if letter.MatchString(path) {
			found = append(found, path)
		}
	}

	// a word that ends its line may belong to the name of a file, unless a search named that file.
	for i, file := range doubted {
		if searched[file] {
			found[i] = file
		}
	}
	return found
}
