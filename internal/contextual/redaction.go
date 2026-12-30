package contextual

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/session"
)

var runReference = regexp.MustCompile(`\bid: ([a-f0-9]{6,24})\b`)

// TrackedID reports whether an id names a known job: whole, or by the leading characters the assistant is shown
// and may write back.
func TrackedID(ids map[string]bool, id string) bool {
	if ids[id] {
		return true
	}
	if len(id) < 6 {
		return false
	}
	for known := range ids {
		if strings.HasPrefix(known, id) {
			return true
		}
	}
	return false
}

// RedactCall redacts the values of a call and keeps known command ids. a name cannot stand for another, so a call whose
// name holds a private value is refused.
func RedactCall(call session.Call, redact func(string) string, ids map[string]bool) (session.Call, error) {
	if call.Name == CommandTool {
		request, err := decodeRequest(string(call.Arguments))
		if err == nil {
			call.Arguments = redactCommand(request, redact)
		}
		return call, err
	}
	if redact(call.Name) != call.Name {
		return call, errors.New("private variable collides with the name of a tool")
	}
	arguments, err := redactArguments(call.Arguments, redact, ids)
	call.Arguments = arguments
	return call, err
}

// RedactAnswer redacts the text of a message and the call an answer made. a call whose private values cannot be hidden is
// left out, and the text says so.
func RedactAnswer(m session.Message, redact func(string) string, ids map[string]bool) session.Message {
	m.Content = RedactActions(m.Content, redact, ids)
	if m.Call == nil || m.Role != "assistant" {
		return m
	}
	call, err := RedactCall(*m.Call, redact, ids)
	if err != nil {
		m.Content, m.Call = strings.TrimSpace(m.Content+"\n\n[invalid private extension arguments]"), nil
		return m
	}
	m.Call = &call
	return m
}

// Hide redacts a message whole, before anything is cut from it: a value cut in two is not recognized any more.
func Hide(m session.Message, redact func(string) string, ids map[string]bool) session.Message {
	if m.Evidence != nil {
		m.Content, m.Evidence = m.Evidence.Render(redact), nil
		return m
	}
	if m.Role == "assistant" {
		m.Content = ModernizeTools(m.Content)
	}
	return RedactAnswer(m, redact, ids)
}

// redactCommand writes a command request with its words redacted.
func redactCommand(request *CommandRequest, redact func(string) string) []byte {
	request.Command, request.Reason, request.Title = redact(request.Command), redact(request.Reason), short(redact(request.Title))
	data, _ := json.Marshal(request)
	return data
}

// redactArguments redacts every value of a tool's arguments but known command ids.
func redactArguments(arguments json.RawMessage, redact func(string) string, ids map[string]bool) (json.RawMessage, error) {
	return modeltool.TransformArguments(arguments, func(value string) (string, error) {
		if TrackedID(ids, value) {
			return value, nil
		}
		return redact(value), nil
	})
}

// RedactActions redacts content while preserving action syntax and known command ids.
func RedactActions(content string, redact func(string) string, ids map[string]bool) string {
	type replacement struct {
		start, end int
		text       string
	}
	var replacements []replacement

	for _, span := range runReference.FindAllStringSubmatchIndex(content, -1) {
		id := content[span[2]:span[3]]
		if TrackedID(ids, id) {
			replacements = append(replacements, replacement{span[2], span[3], id})
		}
	}

	for _, marker := range []string{"wraith-run", "wraith-tool"} {
		for _, section := range commandSections(content, marker) {
			if !section.complete {
				continue
			}

			var data []byte
			if marker == "wraith-run" {
				request, err := decodeRequest(section.text)
				if err != nil {
					continue
				}
				data = redactCommand(request, redact)
			} else {
				var request ToolRequest
				if err := decodeObject(section.text, &request); err != nil {
					continue
				}
				if !TrackedID(ids, request.ID) {
					request.ID = redact(request.ID)
				}
				if command, err := request.command(); command != nil && err == nil {
					request.Arguments = redactCommand(command, redact)
				} else if request.Tool == "extension" {
					arguments, err := redactArguments(request.Arguments, redact, ids)
					if err != nil || request.Name != CommandTool && redact(request.Name) != request.Name {
						replacements = append(replacements, replacement{section.start, section.end, "[invalid private extension arguments]\n"})
						continue
					}
					request.Arguments = arguments
				}
				request.Pattern = redact(request.Pattern)
				data, _ = json.Marshal(request)
			}

			text := "```" + marker + "\n" + string(data) + "\n```\n"
			if section.suggestion {
				text = "```text\n" + marker + " " + string(data) + "\n```\n"
			}
			replacements = append(replacements, replacement{section.start, section.end, text})
		}
	}

	sort.Slice(replacements, func(i, j int) bool {
		if replacements[i].start == replacements[j].start {
			return replacements[i].end > replacements[j].end
		}
		return replacements[i].start < replacements[j].start
	})
	var out strings.Builder
	position := 0

	for _, replacement := range replacements {
		if replacement.start < position {
			continue
		}

		out.WriteString(redact(content[position:replacement.start]))
		out.WriteString(replacement.text)
		position = replacement.end
	}

	out.WriteString(redact(content[position:]))
	return out.String()
}
