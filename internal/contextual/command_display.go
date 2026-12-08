package contextual

import (
	"encoding/json"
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
			out.WriteString("[invalid command request; nothing was run]\n")
		} else {
			out.WriteString("[command request is incomplete]\n")
		}
		position = section.end
	}

	out.WriteString(content[position:])
	return displayTools(out.String(), answered)
}
