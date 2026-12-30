package contextual

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/ollama"
)

var (
	slot        = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9_-]*>|\{\{\s*[A-Za-z_][A-Za-z0-9_-]*\s*\}\}`)
	stub        = regexp.MustCompile(`\b(?:YOUR_[A-Z_]+|REPLACE_ME|TARGET_IP_OR_HOST)\b`)
	placeholder = regexp.MustCompile(slot.String() + "|" + stub.String())
)

// UnclearIntent finds an object that names a tool outside a request block, and one the answer ends with that holds the
// arguments of an offered tool. it needs clarification and is never made actionable as it stands.
func UnclearIntent(content string, offers []ollama.Offer) error {
	for _, section := range commandSections(content, "wraith-tool") {
		var request ToolRequest
		if section.complete && section.suggestion && !placeholder.MatchString(section.text) && decodeObject(section.text, &request) == nil {
			return &ActionProtocolError{}
		}
	}

	end := strings.TrimRight(content, "`~ \t\r\n")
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
		if object["tool"] != nil {
			return &ActionProtocolError{}
		}
		if tool := argumentsOf(candidate, offers); tool != "" && strings.HasSuffix(end, candidate) {
			return &ActionProtocolError{Tool: tool}
		}
	}
	return nil
}

// argumentsOf names the offered tool whose arguments an object is, if it is only one. a tool that needs a single field
// is left out: an object with that field may be anything.
func argumentsOf(object string, offers []ollama.Offer) string {
	name := ""
	for _, offer := range offers {
		var needs struct{ Required []string }
		if json.Unmarshal(offer.Parameters, &needs) == nil && len(needs.Required) > 1 && offer.Check(json.RawMessage(object)) == nil {
			if name != "" {
				return ""
			}
			name = offer.Name
		}
	}
	return name
}

// OneFence gives a request the block it belongs in, so a slip in how it is written costs no second answer: a marker on
// a line of its own above a json fence becomes the block it names, and an answer that ends with a request object in a
// plain or json fence ends with that request.
func OneFence(content string) string {
	return closed(hoisted(content))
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
		case line == "wraith-tool":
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

// closed names the fence an answer ends with when its body is a request object and nothing else.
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
	if json.Unmarshal([]byte(body), &object) != nil || placeholder.MatchString(body) || object["tool"] == nil {
		return content
	}
	for field := range object {
		if !slices.Contains([]string{"tool", "name", "arguments"}, field) {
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
	lines[open] = strings.Replace(lines[open], strings.TrimSpace(lines[open]), "```wraith-tool", 1)
	return strings.Join(lines, "") + "\n"
}
