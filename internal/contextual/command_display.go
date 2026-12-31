package contextual

import (
	"encoding/json"
	"io"
	"slices"
	"strings"
	"unicode"
)

type commandSection struct {
	start, end int
	text, raw  string
	complete   bool
	suggestion bool
}

// commandSections preserves source boundaries and keeps fenced examples non-actionable. outside a fence a line that
// starts with the marker is a request when an object follows, or nothing yet; else it only speaks of the marker.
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
				end, bodyStart := i+1, offset+len(lines[i])
				bodyEnd := bodyStart
				for end < len(lines) && strings.TrimSpace(lines[end]) != mark {
					bodyEnd += len(lines[end])
					end++
				}
				body := content[bodyStart:bodyEnd]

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
		} else if !strings.HasPrefix(line, marker) || !opensObject(content[offset:], marker) {
			offset += len(lines[i])
			continue
		}

		section := commandSection{start: offset}
		if mark != "" {
			offset += len(lines[i])
			bodyStart, bodyEnd := offset, offset
			for i++; i < len(lines); i++ {
				offset += len(lines[i])
				if strings.TrimSpace(lines[i]) == mark {
					section.complete = true
					break
				}
				bodyEnd = offset
			}
			section.text = content[bodyStart:bodyEnd]
			section.raw = section.text
		} else {
			bodyStart := offset + strings.Index(lines[i], marker) + len(marker)
			section.text = strings.TrimSpace(strings.TrimPrefix(line, marker))
			offset += len(lines[i])

			decoder := json.NewDecoder(io.MultiReader(strings.NewReader(section.text), strings.NewReader("\n"), strings.NewReader(content[offset:])))
			var raw json.RawMessage
			section.complete = decoder.Decode(&raw) == nil
			remaining := int(decoder.InputOffset()) - len(section.text) - 1
			var body strings.Builder
			body.WriteString(section.text)
			for i+1 < len(lines) && (!section.complete || remaining > 0) {
				i++
				body.WriteByte('\n')
				body.WriteString(lines[i])
				offset += len(lines[i])
				remaining -= len(lines[i])
			}
			section.text = body.String()
			section.raw = content[bodyStart:offset]
		}

		section.end = offset
		sections = append(sections, section)
	}

	return sections
}

// opensObject reports whether an object follows the first marker of a text, or may still follow. a list of objects is
// a request too, so that it is corrected.
func opensObject(text, marker string) bool {
	_, text, _ = strings.Cut(text, marker)
	text = strings.TrimLeftFunc(text, unicode.IsSpace)
	if strings.HasPrefix(text, "[") {
		text = strings.TrimLeftFunc(text[1:], unicode.IsSpace)
	}
	return text == "" || text[0] == '{'
}

// DisplayContent replaces internal action syntax with readable commands, reasons and output labels.
func DisplayContent(content string) string { return display(content, false) }

// DisplayAnswered is DisplayContent for a reply whose request has been answered: the request is left out,
// because the notice that follows it names the command or tool with its outcome.
func DisplayAnswered(content string) string { return display(content, true) }

// display shows a run request as its command and reason. an answered one is left out:
// the row below says it again, with the result.
func display(content string, answered bool) string {
	var out strings.Builder
	position := 0

	for _, section := range commandSections(content, "wraith-run") {
		out.WriteString(content[position:section.start])
		if section.complete {
			out.WriteString(displayCommand(section.text, answered))
		} else {
			out.WriteString("[command request is incomplete]\n")
		}
		position = section.end
	}

	out.WriteString(content[position:])
	return displayMisnamed(displayTools(out.String(), answered))
}

// displayCommand shows the object of a command request, or says why nothing was run.
func displayCommand(text string, answered bool) string {
	request, err := decodeRequest(text)
	if err != nil {
		return unrun(text, err.Error(), "[invalid command request; nothing was run]")
	}
	if answered && !unfilled(request.Command) {
		return ""
	}
	fence := "```"
	for strings.Contains(request.Command, fence) {
		fence += "`"
	}
	return fence + "sh\n" + request.Command + "\n" + fence + "\n\nreason: " + request.Reason + "\n"
}

// displayMisnamed shows a block whose name misses a request's as what it said, and says it was not taken.
func displayMisnamed(content string) string {
	for _, name := range []string{"wraith_run", "wraith_tool"} {
		var out strings.Builder
		position := 0
		for _, section := range commandSections(content, name) {
			out.WriteString(content[position:section.start])
			out.WriteString(unrun(section.text, "the block is named "+name+", and a request is named "+strings.ReplaceAll(name, "_", "-"), "[invalid request; nothing was run]"))
			position = section.end
		}
		out.WriteString(content[position:])
		content = out.String()
	}
	return content
}

const unrunValue = 400

// unrun shows the command and the fields that can be read of a request that was not taken, or unreadable.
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

// looseFields reads a request's fields, then its arguments', through surplus closing braces.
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
	for _, name := range []string{"name", "title", "command", "reason", "background", "notify"} {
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
