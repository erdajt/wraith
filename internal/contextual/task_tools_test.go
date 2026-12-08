package contextual

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
)

const taskID = "0123456789abcdef01234567"

func fenced(body string) string { return "```wraith-tool\n" + body + "\n```" }

func TestTaskToolsParseInBothProtocols(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		tool, arguments string
		lines           runner.Query
	}{
		{"task_output", `"id":"` + taskID + `"`, runner.Query{}},
		{"task_output", `"id":"` + taskID + `","offset":41,"limit":200`, runner.Query{From: 41, Limit: 200}},
		{"task_search", `"id":"` + taskID + `","pattern":"open","regex":true,"ignore_case":true,"before":10,"after":10,"offset":3,"limit":5`, runner.Query{Pattern: "open", Regex: true, IgnoreCase: true, Before: 10, After: 10, From: 3, Limit: 5}},
		{"task_stop", `"id":"` + taskID + `"`, runner.Query{}},
	} {
		text, err := RequestedTool(fenced(`{"tool":"` + test.tool + `",` + test.arguments + `}`))
		if err != nil || text == nil || text.Tool != test.tool || text.ID != taskID || text.Lines() != test.lines {
			t.Fatalf("%s did not parse from text: %+v %v", test.tool, text, err)
		}
		if err := ValidateTool(text, "agent", nil); err != nil {
			t.Fatalf("%s was refused in agent mode: %v", test.tool, err)
		}
		if err := ValidateTool(text, "blocks", nil); err == nil {
			t.Fatalf("%s was accepted outside agent mode", test.tool)
		}

		content, err := NormalizeAction("agent", "", []ollama.Call{{Name: test.tool, Arguments: json.RawMessage(`{` + test.arguments + `}`)}})
		native, parseErr := RequestedTool(content)
		if err != nil || parseErr != nil || native == nil || native.Tool != test.tool || native.ID != taskID || native.Lines() != test.lines {
			t.Fatalf("%s did not normalise from a native call: %q %v %v", test.tool, content, err, parseErr)
		}
		if command, err := RequestedCommand(content); err != nil || command != nil {
			t.Fatalf("%s became an execution request", test.tool)
		}
	}
}

func TestTaskToolsRefuseFieldsThatDoNotBelong(t *testing.T) {
	t.Parallel()
	for body, message := range map[string]string{
		`{"tool":"task_stop","id":"` + taskID + `","limit":1}`:                   "task_stop takes only an id",
		`{"tool":"task_stop","id":"` + taskID + `","offset":2}`:                  "task_stop takes only an id",
		`{"tool":"task_stop","id":"` + taskID + `","pattern":"x"}`:               "task_stop takes only an id",
		`{"tool":"task_output","id":"` + taskID + `","pattern":"x"}`:             "search with task_search",
		`{"tool":"task_output","id":"` + taskID + `","before":1}`:                "search with task_search",
		`{"tool":"task_output","id":"` + taskID + `","regex":true}`:              "search with task_search",
		`{"tool":"task_search","id":"` + taskID + `"}`:                           "task_search requires a pattern",
		`{"tool":"task_search","id":"` + taskID + `","pattern":""}`:              "task_search requires a pattern",
		`{"tool":"task_output","id":"` + taskID + `","from":3}`:                  "offset, a one-based line number, instead of from",
		`{"tool":"task_output","id":"` + taskID + `","offset":-201}`:             "counts back from the last line",
		`{"tool":"task_search","id":"` + taskID + `","pattern":"x","offset":-1}`: "invalid output query bounds",
		`{"tool":"task_output","id":"` + taskID + `","limit":201}`:               "invalid output query bounds",
		`{"tool":"task_search","id":"` + taskID + `","pattern":"x","after":11}`:  "invalid output query bounds",
		`{"tool":"task_output","id":"short"}`:                                    "invalid command id",
		`{"tool":"task_output"}`:                                                 "invalid command id",
		`{"tool":"execute","id":"` + taskID + `"}`:                               "unknown tool",
	} {
		if request, err := RequestedTool(fenced(body)); err == nil || request != nil || !strings.Contains(err.Error(), message) {
			t.Errorf("%s: got %v, want %q", body, err, message)
		}
	}
	long := `{"tool":"task_search","id":"` + taskID + `","pattern":"` + strings.Repeat("x", 4097) + `"}`
	if _, err := RequestedTool(fenced(long)); err == nil {
		t.Error("oversized pattern accepted")
	}
}

// TestRemovedToolNamesAreRefusedWithTheirReplacement pins the correction the model reads when it asks to poll.
func TestRemovedToolNamesAreRefusedWithTheirReplacement(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"poll", "output"} {
		request, err := RequestedTool(fenced(`{"tool":"` + tool + `","id":"` + taskID + `"}`))
		if request != nil || err == nil || !strings.Contains(err.Error(), tool+" was removed") || !strings.Contains(err.Error(), "never poll") || !strings.Contains(err.Error(), "task_output") {
			t.Fatalf("%s was not refused with its replacement: %v", tool, err)
		}
		if err := ValidateTool(&ToolRequest{Tool: tool, ID: taskID}, "agent", nil); err == nil {
			t.Fatalf("%s passed validation", tool)
		}
	}
	for _, name := range []string{"read_output", "poll", "output"} {
		content, err := NormalizeAction("agent", "", []ollama.Call{{Name: name, Arguments: json.RawMessage(`{"tool":"poll","id":"` + taskID + `"}`)}})
		if content != "" || err == nil || !strings.Contains(err.Error(), name+" was removed") || !strings.Contains(err.Error(), "task_stop") {
			t.Fatalf("native %s was not refused with its replacement: %q %v", name, content, err)
		}
	}
	for _, tool := range ActionTools("agent") {
		if tool.Function.Name == "read_output" || strings.Contains(string(tool.Function.Parameters), `"poll"`) {
			t.Fatalf("a removed tool is still offered: %s", tool.Function.Name)
		}
	}
	if names := toolNames(ActionTools("agent")); names != "request_command task_output task_search task_stop" {
		t.Fatalf("agent tools: %s", names)
	}
	if names := toolNames(ActionTools("blocks")); names != "request_command" {
		t.Fatalf("blocks tools: %s", names)
	}
}

func toolNames(tools []ollama.Tool) string {
	names := make([]string, len(tools))
	for index, tool := range tools {
		names[index] = tool.Function.Name
		if !json.Valid(tool.Function.Parameters) {
			return "invalid schema for " + tool.Function.Name
		}
	}
	return strings.Join(names, " ")
}

// TestStoredBlocksFromOlderBuildsDisplayAndTravelInTheNewVocabulary keeps old transcripts readable.
// the history sent to the model uses the current names, so it has nothing removed to copy.
func TestStoredBlocksFromOlderBuildsDisplayAndTravelInTheNewVocabulary(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ stored, label, sent string }{
		{`{"tool":"poll","id":"` + taskID + `"}`, "[poll · command " + taskID + "]", `{"tool":"task_output","id":"` + taskID + `"}`},
		{`{"tool":"output","id":"` + taskID + `","from":41,"limit":20}`, "[output · command " + taskID + "]", `{"tool":"task_output","id":"` + taskID + `","offset":41,"limit":20}`},
		{`{"tool":"output","id":"` + taskID + `","pattern":"open","regex":true,"from":2,"before":1}`, "[output · command " + taskID + "]", `{"tool":"task_search","id":"` + taskID + `","offset":2,"pattern":"open","regex":true,"before":1}`},
	} {
		if display := DisplayContent("before\n" + fenced(test.stored)); !strings.Contains(display, test.label) || strings.Contains(display, "invalid") {
			t.Fatalf("stored block no longer displays: %q", display)
		}
		sent := ModernizeTools("before\n" + fenced(test.stored) + "\nafter")
		if !strings.HasPrefix(sent, "before\n```wraith-tool\n"+test.sent+"\n```") || !strings.HasSuffix(sent, "after") {
			t.Fatalf("stored block travels as %q, want %s", sent, test.sent)
		}
		if request, err := RequestedTool(sent); err != nil || request == nil {
			t.Fatalf("rewritten block is not a valid request: %v", err)
		}
		if again := ModernizeTools(sent); again != sent {
			t.Fatalf("rewriting is not stable: %q", again)
		}
	}
}

// TestOnlyStoredRequestsAreRenamed leaves redaction, suggestions, unfinished blocks and current requests alone.
func TestOnlyStoredRequestsAreRenamed(t *testing.T) {
	t.Parallel()
	poll := `{"tool":"poll","id":"` + taskID + `"}`
	plain := func(s string) string { return s }
	if redacted := RedactActions(fenced(poll), plain, map[string]bool{taskID: true}); !strings.Contains(redacted, `"tool":"poll"`) {
		t.Fatalf("redaction renamed a tool: %q", redacted)
	}
	for _, untouched := range []string{
		"```text\nwraith-tool " + poll + "\n```",
		"```wraith-tool\n" + poll,
		fenced(`{"tool":"task_output","id":"` + taskID + `"}`),
		fenced(`{"tool":"extension","name":"inspect","arguments":{}}`),
		"plain prose about poll and output",
	} {
		if got := ModernizeTools(untouched); got != untouched {
			t.Errorf("rewrote %q as %q", untouched, got)
		}
	}
}

// TestTaskOutputReadsFromTheEnd accepts a negative offset as lines counted back from the last one.
func TestTaskOutputReadsFromTheEnd(t *testing.T) {
	request, err := RequestedTool(fenced(`{"tool":"task_output","id":"` + taskID + `","offset":-20}`))
	if err != nil || request == nil || request.Lines().From != -20 {
		t.Fatalf("a read from the end was refused: %+v %v", request, err)
	}
}
