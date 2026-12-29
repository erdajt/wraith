package contextual

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// TestActionRedactionPreservesKeysAndKnownIds keeps the first eight characters of a known id whole too, in a request
// and where prose quotes a receipt: the assistant is shown those and writes them back. the same characters of no
// known job are ordinary text.
func TestActionRedactionPreservesKeysAndKnownIds(t *testing.T) {
	snapshot := variables.NewSnapshot([]variables.Entry{{Name: "TOKEN", Value: "ab"}, {Name: "FIELD", Value: "command"}}, nil)
	id := strings.Repeat("ab", 12)
	call := func(arguments string) string {
		return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"task_search\",\"arguments\":" + arguments + "}\n```"
	}
	content := "check ab\n" + call(`{"id":"`+id+`","pattern":"ab"}`)
	redacted := RedactActions(content, snapshot.Redact, map[string]bool{id: true})
	request, err := RequestedTool(redacted)
	if err != nil || request == nil || string(request.Arguments) != `{"id":"`+id+`","pattern":"wraith::TOKEN"}` || !strings.HasPrefix(redacted, "check wraith::TOKEN") {
		t.Fatalf("tool redaction: %s %v", redacted, err)
	}

	short := "see id: " + id[:8] + "\n" + call(`{"id":"`+id[:8]+`"}`)
	redacted = RedactActions(short, snapshot.Redact, map[string]bool{id: true})
	if request, err = RequestedTool(redacted); err != nil || request == nil || string(request.Arguments) != `{"id":"`+id[:8]+`"}` || !strings.HasPrefix(redacted, "see id: "+id[:8]+"\n") {
		t.Fatalf("the start of a known id was not kept whole: %s %v", redacted, err)
	}
	if unknown := RedactActions(short, snapshot.Redact, map[string]bool{strings.Repeat("cd", 12): true}); strings.Contains(unknown, id[:8]) {
		t.Fatalf("characters that name no known job were kept from redaction: %s", unknown)
	}

	command := "```wraith-run\n{\"command\":\"printf ab\",\"reason\":\"inspect command\"}\n```"
	requestCommand, err := RequestedCommand(RedactActions(command, snapshot.Redact, nil))
	if err != nil || requestCommand == nil || requestCommand.Command != "printf wraith::TOKEN" || requestCommand.Reason != "inspect wraith::FIELD" {
		t.Fatalf("command redaction: %+v %v", requestCommand, err)
	}
}

// TestACommandIsRedactedInTheBlockOfEveryTool hides private values in all its words and none in its field names.
func TestACommandIsRedactedInTheBlockOfEveryTool(t *testing.T) {
	redact := func(text string) string {
		return strings.NewReplacer("private.example", "wraith::HOST", "command", "wraith::WORD").Replace(text)
	}
	put := func(where string) string {
		call := session.Call{Name: CommandTool, Arguments: []byte(`{"command":"ping ` + where + `","reason":"ask ` + where + `","title":"see ` + where + `"}`)}
		return Put(session.Message{Role: "assistant", Content: "one command", Call: &call})
	}
	if got := RedactActions(put("private.example"), redact, nil); got != strings.Replace(put("wraith::HOST"), "one command", "one wraith::WORD", 1) {
		t.Fatalf("got %s", got)
	}
}

func TestRedactionDoesNotTurnSuggestionsIntoActions(t *testing.T) {
	snapshot := variables.NewSnapshot([]variables.Entry{{Name: "TOKEN", Value: "ab"}}, nil)
	content := "```sh\nwraith-run {\"command\":\"printf ab\",\"reason\":\"example\"}\n```"
	redacted := RedactActions(content, snapshot.Redact, nil)
	request, err := RequestedCommand(redacted)
	if err != nil || request != nil || !strings.Contains(redacted, "wraith::TOKEN") {
		t.Fatalf("suggestion became actionable: %s", redacted)
	}
}

// TestCommandRequestCarriesAShortTitle reads the title of a request, keeps it to one short line and redacts it
// like the rest of the request, and still takes a request that has none.
func TestCommandRequestCarriesAShortTitle(t *testing.T) {
	request, err := RequestedCommand("```wraith-run\n{\"title\":\"verify\\n the   file\",\"command\":\"cat hi\",\"reason\":\"check it\"}\n```")
	if err != nil || request == nil || request.Title != "verify the file" {
		t.Fatalf("title: %+v %v", request, err)
	}
	long, err := RequestedCommand("```wraith-run\n{\"title\":\"" + strings.Repeat("word ", 30) + "\",\"command\":\"true\",\"reason\":\"r\"}\n```")
	if err != nil || len([]rune(long.Title)) != 60 || !strings.HasSuffix(long.Title, "…") {
		t.Fatalf("a long title was not shortened: %+v %v", long, err)
	}
	if bare, err := RequestedCommand("```wraith-run\n{\"command\":\"true\",\"reason\":\"r\"}\n```"); err != nil || bare == nil || bare.Title != "" {
		t.Fatalf("a request without a title was refused: %+v %v", bare, err)
	}
	snapshot := variables.NewSnapshot([]variables.Entry{{Name: "HOST", Value: "private.example"}}, nil)
	redacted := RedactActions("```wraith-run\n{\"title\":\"scan private.example\",\"command\":\"true\",\"reason\":\"r\"}\n```", snapshot.Redact, nil)
	if strings.Contains(redacted, "private.example") || !strings.Contains(redacted, "scan wraith::HOST") {
		t.Fatalf("a private value stayed in the title: %s", redacted)
	}
}
