package contextual

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/session"
)

const taskID = "0123456789abcdef01234567"

func fenced(body string) string { return "```wraith-tool\n" + body + "\n```" }

// earlierShapes pairs a request as older builds wrote it with the call it means today.
var earlierShapes = []struct{ stored, name, arguments string }{
	{`{"tool":"poll","id":"` + taskID + `"}`, "task_output", `{"id":"` + taskID + `"}`},
	{`{"tool":"output","id":"` + taskID + `","from":41,"limit":20}`, "task_output", `{"id":"` + taskID + `","limit":20,"offset":41}`},
	{`{"tool":"output","id":"` + taskID + `","pattern":"open","regex":true,"from":2,"before":1}`, "task_search", `{"before":1,"id":"` + taskID + `","offset":2,"pattern":"open","regex":true}`},
	{`{"tool":"task_output","id":"` + taskID + `","offset":-20}`, "task_output", `{"id":"` + taskID + `","offset":-20}`},
	{`{"tool":"task_search","id":"` + taskID + `","pattern":"open","ignore_case":true,"after":3}`, "task_search", `{"after":3,"id":"` + taskID + `","ignore_case":true,"pattern":"open"}`},
	{`{"tool":"task_stop","id":"` + taskID + `"}`, "task_stop", `{"id":"` + taskID + `"}`},
}

// TestRequestsInAnEarlierShapeAreCallsToTheToolOfThatName reads a request written the way older builds asked to
// read or stop a job as the call to the extension tool that took the name over.
// a field that does not belong to the tool travels with the call, where the tool's schema refuses it.
func TestRequestsInAnEarlierShapeAreCallsToTheToolOfThatName(t *testing.T) {
	t.Parallel()
	for _, shape := range earlierShapes {
		request, err := RequestedTool(fenced(shape.stored))
		if err != nil || request == nil || request.Tool != "extension" || request.Name != shape.name || string(request.Arguments) != shape.arguments || request.ID != "" {
			t.Fatalf("%s was read as %+v %v", shape.stored, request, err)
		}
		if command, err := RequestedCommand(fenced(shape.stored)); err != nil || command != nil {
			t.Fatalf("%s became an execution request", shape.stored)
		}
	}
	for stored, arguments := range map[string]string{
		`{"tool":"task_stop","id":"` + taskID + `","limit":5,"pattern":"x"}`:      `{"id":"` + taskID + `","limit":5,"pattern":"x"}`,
		`{"tool":"task_output","id":"` + taskID + `","pattern":"x","regex":true}`: `{"id":"` + taskID + `","pattern":"x","regex":true}`,
		`{"tool":"task_search","id":"` + taskID + `"}`:                            `{"id":"` + taskID + `"}`,
	} {
		if request, err := RequestedTool(fenced(stored)); err != nil || request == nil || string(request.Arguments) != arguments {
			t.Fatalf("%s lost a field: %+v %v", stored, request, err)
		}
	}
	for _, body := range []string{`{"tool":"execute","id":"` + taskID + `"}`, `{"tool":"task_output","id":"` + taskID + `","name":"other"}`, `{"tool":"extension","name":"inspect","arguments":{},"id":"` + taskID + `"}`} {
		if request, err := RequestedTool(fenced(body)); err == nil || request != nil {
			t.Errorf("%s was accepted as %+v", body, request)
		}
	}
}

// TestReadingAndStoppingJobsIsLeftToPackages keeps those tools out of what the core says: a call to one of their
// names is valid only when a package offers it.
func TestReadingAndStoppingJobsIsLeftToPackages(t *testing.T) {
	t.Parallel()
	for _, text := range []string{NativePolicy("agent", false), NativePolicy("agent", true), AgentPrompt} {
		for _, name := range []string{"task_output", "task_search", "task_stop"} {
			if strings.Contains(text, name) {
				t.Fatalf("the core's instructions still name %s", name)
			}
		}
	}

	call := []session.Call{{Name: "task_output", Arguments: json.RawMessage(`{"id":"` + taskID + `","offset":3}`)}}
	if err := CheckCalls(offering("agent", nil), "", call); err == nil {
		t.Fatal("a call to a tool nothing offers was accepted")
	}
	catalog, err := modeltool.NewCatalog([]modeltool.Definition{{Name: "task_output", Parameters: json.RawMessage(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"},"offset":{"type":"integer"}},"additionalProperties":false}`)}})
	if err != nil {
		t.Fatal(err)
	}
	err = CheckCalls(offering("agent", catalog), "", call)
	content := Put(session.Message{Role: "assistant", Call: &call[0]})
	request, parseErr := RequestedTool(content)
	if err != nil || parseErr != nil || request == nil || request.Tool != "extension" || request.Name != "task_output" || string(request.Arguments) != `{"id":"`+taskID+`","offset":3}` {
		t.Fatalf("a call to an offered tool did not normalise: %q %v %v", content, err, parseErr)
	}
}

// TestStoredBlocksFromOlderBuildsDisplayAndTravelInTodaysShape keeps old transcripts readable.
// the history sent to the model holds only today's shape, so it has nothing that is gone to copy.
func TestStoredBlocksFromOlderBuildsDisplayAndTravelInTodaysShape(t *testing.T) {
	t.Parallel()
	for _, shape := range earlierShapes {
		if display := DisplayContent("before\n" + fenced(shape.stored)); !strings.Contains(display, "[tool · "+shape.name+"]") || strings.Contains(display, "invalid") {
			t.Fatalf("stored block no longer displays: %q", display)
		}
		today := `{"tool":"extension","name":"` + shape.name + `","arguments":` + shape.arguments + `}`
		sent := ModernizeTools("before\n" + fenced(shape.stored) + "\nafter")
		if !strings.HasPrefix(sent, "before\n```wraith-tool\n"+today+"\n```") || !strings.HasSuffix(sent, "after") {
			t.Fatalf("stored block travels as %q, want %s", sent, today)
		}
		if request, err := RequestedTool(sent); err != nil || request == nil {
			t.Fatalf("rewritten block is not a valid request: %v", err)
		}
		if again := ModernizeTools(sent); again != sent {
			t.Fatalf("rewriting is not stable: %q", again)
		}
	}
}

// TestEveryOldBlockOfAnAnswerIsRewritten takes them in the order they stand in, also those in the block of the other kind.
func TestEveryOldBlockOfAnAnswerIsRewritten(t *testing.T) {
	poll, today := earlierShapes[0], commandBlock("ls")
	content := fenced(poll.stored) + "\none\n```wraith-run\n{\"command\":\"ls\",\"reason\":\"look\"}\n```\ntwo\n```wraith-run\n" + poll.stored + "\n```\n" + fenced(`{"command":"ls","reason":"look"}`)
	call := fenced(`{"tool":"extension","name":"`+poll.name+`","arguments":`+poll.arguments+`}`) + "\n"
	if got := ModernizeTools(content); got != call+"one\n"+today+"two\n"+call+today {
		t.Fatalf("got\n%s", got)
	}
}

// TestOnlyStoredRequestsAreRewritten leaves redaction, suggestions, unfinished blocks and today's requests alone.
func TestOnlyStoredRequestsAreRewritten(t *testing.T) {
	t.Parallel()
	poll := `{"tool":"poll","id":"` + taskID + `"}`
	plain := func(s string) string { return s }
	if redacted := RedactActions(fenced(poll), plain, map[string]bool{taskID: true}); !strings.Contains(redacted, `"tool":"poll"`) {
		t.Fatalf("redaction rewrote a request: %q", redacted)
	}
	for _, untouched := range []string{
		"```text\nwraith-tool " + poll + "\n```",
		"```wraith-tool\n" + poll,
		fenced(`{"tool":"extension","name":"inspect","arguments":{}}`),
		"plain prose about poll and output",
	} {
		if got := ModernizeTools(untouched); got != untouched {
			t.Errorf("rewrote %q as %q", untouched, got)
		}
	}
}
