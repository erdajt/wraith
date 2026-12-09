package contextual

import (
	"encoding/json"
	"slices"
	"strings"
)

type commandSection struct {
	start, end int
	text       string
	complete   bool
	suggestion bool
}

// commandSections locates action sections while distinguishing examples from execution requests.
func commandSections(content, marker string) []commandSection {
	lines := strings.SplitAfter(content, "\n")
	var sections []commandSection
	offset := 0
	fence := ""

	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if fence != "" {
			if line == fence {
				fence = ""
			}
			offset += len(lines[i])
			continue
		}

		mark := ""
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			n := 0
			for n < len(line) && line[n] == line[0] {
				n++
			}
			mark = line[:n]
			if strings.TrimSpace(strings.TrimPrefix(line, mark)) != marker {
				end, body := i+1, ""
				for end < len(lines) && strings.TrimSpace(lines[end]) != mark {
					body += lines[end]
					end++
				}

				if strings.HasPrefix(strings.TrimSpace(body), marker) {
					section := commandSection{start: offset, suggestion: true, complete: end < len(lines)}
					section.text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(body), marker))
					for i <= end && i < len(lines) {
						offset += len(lines[i])
						i++
					}
					i--
					section.end = offset
					sections = append(sections, section)
				} else {
					fence = mark
					offset += len(lines[i])
				}
				continue
			}
		} else if !strings.HasPrefix(line, marker) {
			offset += len(lines[i])
			continue
		}

		section := commandSection{start: offset}
		if mark != "" {
			offset += len(lines[i])
			for i++; i < len(lines); i++ {
				offset += len(lines[i])
				if strings.TrimSpace(lines[i]) == mark {
					section.complete = true
					break
				}
				section.text += lines[i]
			}
		} else {
			section.text = strings.TrimSpace(strings.TrimPrefix(line, marker))
			offset += len(lines[i])

			for {
				var raw json.RawMessage
				decoder := json.NewDecoder(strings.NewReader(section.text))
				if decoder.Decode(&raw) == nil {
					section.complete = true
					break
				}

				if i+1 >= len(lines) {
					break
				}
				i++
				section.text += "\n" + lines[i]
				offset += len(lines[i])
			}
		}

		section.end = offset
		sections = append(sections, section)
	}

	return sections
}

// DisplayContent replaces internal action syntax with readable commands, reasons and output labels.
func DisplayContent(content string) string { return display(content, false) }

// DisplayAnswered is DisplayContent for a reply whose request has been answered: the request is left out,
// because the notice that follows it names the command or tool with its outcome.
func DisplayAnswered(content string) string { return display(content, true) }

func display(content string, answered bool) string {
	var out strings.Builder
	position := 0

	for _, section := range commandSections(content, "wraith-run") {
		out.WriteString(content[position:section.start])
		request, err := decodeRequest(section.text)
		if section.complete && err == nil && answered {
			// said again, with the result, by the row below.
		} else if section.complete && err == nil {
			fence := "```"
			for strings.Contains(request.Command, fence) {
				fence += "`"
			}
			out.WriteString(fence + "sh\n" + request.Command + "\n" + fence + "\n\nreason: " + request.Reason + "\n")
		} else if section.complete {
			out.WriteString(unrun(section.text, err.Error(), "[invalid command request; nothing was run]"))
		} else {
			out.WriteString("[command request is incomplete]\n")
		}
		position = section.end
	}

	out.WriteString(content[position:])
	return displayMisnamed(displayTools(out.String(), answered))
}

// misnamed are the names a model gives a request block when it misses the name. such a block requests nothing.
var misnamed = map[string]string{"wraith_run": "wraith-run", "wraith_tool": "wraith-tool"}

// displayMisnamed shows a block with a missed name as the request it was meant to be and says it was not taken.
func displayMisnamed(content string) string {
	for _, name := range []string{"wraith_run", "wraith_tool"} {
		var out strings.Builder
		position := 0
		for _, section := range commandSections(content, name) {
			out.WriteString(content[position:section.start])
			out.WriteString(unrun(section.text, "the block is named "+name+", and a request is named "+misnamed[name], "[invalid request; nothing was run]"))
			position = section.end
		}
		out.WriteString(content[position:])
		content = out.String()
	}
	return content
}

const unrunValue = 400

// unrun shows what can still be read of a request that was not taken: the command as a command, and every
// other field on a line of its own. unreadable is what is shown when nothing can be read.
func unrun(text, why, unreadable string) string {
	fields := looseFields(text)
	if len(fields) == 0 {
		return unreadable + "\n"
	}
	var out strings.Builder
	out.WriteString("request not run: " + why + "\n")
	for _, field := range fields {
		if field[0] != "command" {
			continue
		}
		fence := "```"
		for strings.Contains(field[1], fence) {
			fence += "`"
		}
		out.WriteString("\n" + fence + "sh\n" + field[1] + "\n" + fence + "\n")
	}
	out.WriteString("\n")
	for _, field := range fields {
		if field[0] == "command" {
			continue
		}
		value := []rune(strings.Join(strings.Fields(field[1]), " "))
		if len(value) > unrunValue {
			value = append(value[:unrunValue], '…')
		}
		out.WriteString("- " + field[0] + ": " + string(value) + "\n")
	}
	return out.String()
}

// looseFields reads the fields of a request object that may have surplus closing braces: its own in a fixed
// order, then those of its arguments.
func looseFields(text string) [][2]string {
	text = strings.TrimSpace(text)
	var object map[string]json.RawMessage
	for range 4 {
		if json.Unmarshal([]byte(text), &object) == nil {
			break
		}
		object = nil
		if !strings.HasSuffix(text, "}") {
			return nil
		}
		text = strings.TrimSpace(strings.TrimSuffix(text, "}"))
	}
	said := func(raw json.RawMessage) string {
		var value string
		if json.Unmarshal(raw, &value) == nil {
			return value
		}
		return string(raw)
	}
	var fields [][2]string
	for _, name := range []string{"name", "title", "command", "reason", "background"} {
		if raw, ok := object[name]; ok {
			label := name
			if name == "name" {
				label = "tool"
			}
			fields = append(fields, [2]string{label, said(raw)})
		}
	}
	var arguments map[string]json.RawMessage
	if json.Unmarshal(object["arguments"], &arguments) == nil {
		names := make([]string, 0, len(arguments))
		for name := range arguments {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			fields = append(fields, [2]string{name, said(arguments[name])})
		}
	}
	return fields
}
