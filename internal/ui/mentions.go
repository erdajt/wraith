package ui

import (
	"regexp"
	"strings"

	"github.com/erdajt/wraith/internal/session"
)

var mention = regexp.MustCompile("`?\\b[0-9a-f]{8}(?:[0-9a-f]{16})?\\b`?")

type mentionName struct {
	text  string
	index int
}

// jobNames are the names of the jobs of a conversation, collected when the first one is asked for.
type jobNames struct {
	messages []session.Message
	names    map[string]mentionName
}

func (j *jobNames) of(id string) string {
	if j.names == nil {
		j.names, _ = mentionNames(j.messages, nil, nil)
	}
	return j.names[id].text
}

type mentionBudget struct{ bytes, entries int }

// mentionNames stops each id at its first nonempty name, checking bounded callers before parsing.
func mentionNames(messages []session.Message, wanted map[string]bool, budget *mentionBudget) (map[string]mentionName, bool) {
	names := make(map[string]mentionName)
	for i, message := range messages {
		e := message.Evidence
		if e == nil || len(e.ID) < 8 || wanted != nil && !wanted[e.ID[:8]] || names[e.ID[:8]].text != "" {
			continue
		}
		if budget != nil {
			if budget.entries <= 0 {
				return nil, false
			}
			budget.entries--
			for _, value := range []string{e.ID, e.Title, e.Tool, e.Command} {
				if len(value) > budget.bytes {
					return nil, false
				}
				budget.bytes -= len(value)
			}
		}

		name := mentionName{text: session.Brief(e.Title, e.Tool, e.Command), index: i}
		if name.text == "" {
			name.index = -1
		}
		names[e.ID[:8]] = name
	}
	return names, true
}

// visitMentions shares eligible spans and lets bounded collectors stop before collecting all matches.
func visitMentions(content string, visit func(start, end int, id string) bool) bool {
	base, fenced := 0, false
	for line := range strings.SplitSeq(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
		} else if !fenced {
			for offset, ticks := 0, 0; offset < len(line); {
				at := mention.FindStringIndex(line[offset:])
				if at == nil {
					break
				}
				start, end := offset+at[0], offset+at[1]
				ticks += strings.Count(line[offset:start], "`")
				found := line[start:end]
				id := strings.Trim(found, "`")
				spanned := strings.HasPrefix(found, "`") && strings.HasSuffix(found, "`")
				inside := !spanned && (len(found) != len(id) || ticks%2 == 1)
				if !inside && !visit(base+start, base+end, id) {
					return false
				}
				ticks += strings.Count(found, "`")
				offset = end
			}
		}
		base += len(line) + 1
	}
	return true
}

func mentionLabel(name string) string {
	if cut := []rune(name); len(cut) > 48 {
		name = string(cut[:47]) + "…"
	}
	return plain(name)
}

// mentioned names the first eligible occurrence of each job without changing fenced or longer code spans.
func mentioned(content string, named func(string) string) string {
	if !mention.MatchString(content) {
		return content
	}
	seen := make(map[string]bool)
	var out strings.Builder
	last := 0
	visitMentions(content, func(start, end int, id string) bool {
		name := named(id[:8])
		if name == "" || seen[id[:8]] {
			return true
		}
		seen[id[:8]] = true
		out.WriteString(content[last:start])
		out.WriteString("**" + mentionLabel(name) + "** `" + id[:8] + "`")
		last = end
		return true
	})
	if last == 0 {
		return content
	}
	out.WriteString(content[last:])
	return out.String()
}
