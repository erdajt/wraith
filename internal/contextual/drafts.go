package contextual

import (
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

// Writing separates the answer of a model without native calls, as it streams, into its text and its calls. what it
// gives is for display only: the calls that count are read from the finished answer.
type Writing struct {
	text   string
	calls  [ollama.MaxCalls]ollama.CallDelta
	read   int
	marked bool
}

// Take returns what is new in the answer so far: text, and fragments of calls. the last line waits while it may
// still turn out to open or close a request, and a long answer that makes one is read in steps, not at every word.
func (w *Writing) Take(content string, done bool) (string, []ollama.CallDelta) {
	if !done {
		content = settledLines(content)
	}
	w.marked = done || w.marked || strings.Contains(content[max(0, min(w.read, len(content))-len("wraith-")):], "wraith-")
	if !done && w.marked && len(content)-w.read < w.read/64 {
		return "", nil
	}
	w.read = len(content)

	text, calls := content, []ollama.CallDelta(nil)
	if w.marked {
		calls, text = requestDrafts(content)
	}
	added := ""
	if strings.HasPrefix(text, w.text) {
		added, w.text = text[len(w.text):], text
	}
	var deltas []ollama.CallDelta
	for i, call := range calls {
		sent := &w.calls[i]
		if !strings.HasPrefix(call.Name, sent.Name) || !strings.HasPrefix(call.Arguments, sent.Arguments) {
			continue
		}
		delta := ollama.CallDelta{Index: i, Name: call.Name[len(sent.Name):], Arguments: call.Arguments[len(sent.Arguments):]}
		if delta.Name != "" || delta.Arguments != "" {
			deltas, *sent = append(deltas, delta), call
		}
	}
	return added, deltas
}

// WithoutRequests is the text of an answer without the requests in it, finished or not.
func WithoutRequests(content string) string {
	if _, text := requestDrafts(content); text != content {
		return strings.TrimSpace(text)
	}
	return content
}

// settledLines leaves out a last line that is not whole and may be a fence or the start of a request.
func settledLines(content string) string {
	start := strings.LastIndexByte(content, '\n') + 1
	line := strings.TrimSpace(content[start:])
	mark := strings.TrimLeft(line, "`~")
	fence := line != mark && (mark == "" || len(line)-len(mark) > 2)
	if line == "" || fence || strings.HasPrefix("wraith-tool", line) || strings.HasPrefix("wraith-run", line) {
		return content[:start]
	}
	return content
}

// example reports a request for a command that still has a value to fill in.
func example(section commandSection, own bool) bool {
	if own {
		request, err := decodeRequest(section.text)
		return err == nil && unfilled(request.Command)
	}
	var request ToolRequest
	if decodeObject(section.text, &request) != nil {
		return false
	}
	command, err := request.command()
	return err == nil && command != nil && unfilled(command.Command)
}

// requestDrafts reads the requests of an answer that may not be finished, and its text without them. a line that
// speaks of a marker and a command with a value to fill in are no requests and stay text.
func requestDrafts(content string) (calls []ollama.CallDelta, text string) {
	runs, tools := commandSections(content, "wraith-run"), commandSections(content, "wraith-tool")
	var out strings.Builder
	end := 0
	for len(runs)+len(tools) > 0 {
		command := len(tools) == 0 || len(runs) > 0 && runs[0].start < tools[0].start
		var section commandSection
		if command {
			section, runs = runs[0], runs[1:]
		} else {
			section, tools = tools[0], tools[1:]
		}
		if section.suggestion || section.start < end {
			continue
		}
		body, bare := strings.TrimSpace(section.raw), strings.HasPrefix(strings.TrimSpace(content[section.start:section.end]), "wraith-")
		if bare && body != "" && body[0] != '{' {
			continue
		}
		if section.complete && example(section, command) {
			continue
		}
		out.WriteString(content[end:section.start])
		end = section.end
		if len(calls) == ollama.MaxCalls || bare && body == "" {
			continue
		}

		call := ollama.CallDelta{Index: len(calls)}
		if command {
			call.Name, call.Arguments = CommandTool, section.raw
		} else {
			outer, arguments, err := modeltool.ReadArgumentEnvelope(section.raw, "arguments", "/tool", "/name")
			tool, name := outer.Strings["/tool"], outer.Strings["/name"]
			if err == nil && tool.Complete && tool.Text == "extension" && name.Complete && (name.Text == CommandTool || modeltool.ValidName(name.Text)) {
				call.Name, call.Arguments = name.Text, arguments
			}
		}
		calls = append(calls, call)
	}
	out.WriteString(content[end:])
	return calls, out.String()
}
