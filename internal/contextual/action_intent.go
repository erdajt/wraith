package contextual

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/editor"
)

// UnclearIntent identifies tool objects, and where commands may be requested those of commands, written outside their
// request block. they need clarification and are never made actionable as they stand.
func UnclearIntent(content string, commands bool) error {
	for _, section := range commandSections(content, "wraith-run") {
		if commands && section.complete && section.suggestion && !placeholder.MatchString(section.text) {
			return &ActionProtocolError{Target: "intent"}
		}
	}
	for _, section := range commandSections(content, "wraith-tool") {
		var request ToolRequest
		if !section.complete || !section.suggestion || placeholder.MatchString(section.text) || decodeObject(section.text, &request) != nil {
			continue
		}
		switch {
		case request.Name != CommandTool:
			return &ActionProtocolError{Target: "tool"}
		case commands:
			return &ActionProtocolError{Target: "intent"}
		}
	}

	candidates := strings.Split(content, "\n")
	for _, block := range editor.Blocks(content) {
		if block.Language == "" || block.Language == "json" || block.Language == "text" {
			candidates = append(candidates, block.Text)
		}
	}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if len(candidate) > 32768 || !strings.HasPrefix(candidate, "{") || placeholder.MatchString(candidate) {
			continue
		}

		var object map[string]json.RawMessage
		if json.Unmarshal([]byte(candidate), &object) != nil {
			continue
		}
		if commands && object["command"] != nil && object["reason"] != nil {
			return &ActionProtocolError{Target: "intent"}
		}
		if object["tool"] != nil {
			return &ActionProtocolError{Target: "tool"}
		}
	}
	return nil
}

// OneFence gives a request the block of its kind, so a slip in how it is written costs no second answer:
// an object in the other kind's block changes fence, a marker on a line of its own above a json fence becomes
// the block it names, and an answer that ends with a request object in a plain or json fence ends with that request.
func OneFence(content string) string {
	content = closed(hoisted(content))
	for _, fences := range [][2]string{{"wraith-run", "wraith-tool"}, {"wraith-tool", "wraith-run"}} {
		sections := commandSections(content, fences[0])
		for i := len(sections) - 1; i >= 0; i-- {
			section := sections[i]
			var object map[string]json.RawMessage
			if !section.complete || section.suggestion || json.Unmarshal([]byte(section.text), &object) != nil {
				continue
			}
			other := "command"
			if fences[0] == "wraith-run" {
				other = "tool"
			}
			if own := map[string]string{"tool": "command", "command": "tool"}[other]; object[other] != nil && object[own] == nil {
				block := strings.Replace(content[section.start:section.end], fences[0], fences[1], 1)
				content = content[:section.start] + block + content[section.end:]
			}
		}
	}
	return content
}

// hoisted moves a marker that stands alone on the line above a plain or json fence onto that fence.
func hoisted(content string) string {
	lines := strings.SplitAfter(content, "\n")
	var out strings.Builder
	fence := ""
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		switch {
		case fence != "":
			if line == fence {
				fence = ""
			}
		case line == "wraith-run" || line == "wraith-tool":
			open := i + 1
			for open < len(lines) && strings.TrimSpace(lines[open]) == "" {
				open++
			}
			if open == len(lines) || !slices.Contains([]string{"```", "```json", "```text"}, strings.TrimSpace(lines[open])) {
				break
			}
			end := open + 1
			for end < len(lines) && strings.TrimSpace(lines[end]) != "```" {
				end++
			}
			var object map[string]json.RawMessage
			if end == len(lines) || json.Unmarshal([]byte(strings.Join(lines[open+1:end], "")), &object) != nil {
				break
			}
			out.WriteString("```" + line + "\n" + strings.Join(lines[open+1:end+1], ""))
			i = end
			continue
		case strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~"):
			fence = line[:len(line)-len(strings.TrimLeft(line, line[:1]))]
		}
		out.WriteString(lines[i])
	}
	return out.String()
}

// closed names the fence an answer ends with when its body is a request object and nothing else: the fields
// of a command request with its command and reason, or those of a tool request with its tool.
// a body with a slot left to fill, or under a fence opened earlier and never closed, is an example and is left alone.
func closed(content string) string {
	lines := strings.SplitAfter(strings.TrimRight(content, " \t\r\n"), "\n")
	last := len(lines) - 1
	if last < 2 || strings.TrimSpace(lines[last]) != "```" {
		return content
	}
	open := last - 1
	for open >= 0 && !strings.HasPrefix(strings.TrimSpace(lines[open]), "```") {
		open--
	}
	if open < 0 || !slices.Contains([]string{"```", "```json"}, strings.TrimSpace(lines[open])) {
		return content
	}
	var object map[string]json.RawMessage
	body := strings.Join(lines[open+1:last], "")
	if json.Unmarshal([]byte(body), &object) != nil || placeholder.MatchString(body) {
		return content
	}
	marker, fields := "wraith-run", []string{"title", "command", "reason", "background", "notify"}
	if object["tool"] != nil {
		marker, fields = "wraith-tool", []string{"tool", "name", "arguments"}
	} else if object["command"] == nil || object["reason"] == nil {
		return content
	}
	for field := range object {
		if !slices.Contains(fields, field) {
			return content
		}
	}
	fences := 0
	for _, line := range lines[:open] {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fences++
		}
	}
	if fences%2 != 0 {
		return content
	}
	lines[open] = strings.Replace(lines[open], strings.TrimSpace(lines[open]), "```"+marker, 1)
	return strings.Join(lines, "") + "\n"
}
