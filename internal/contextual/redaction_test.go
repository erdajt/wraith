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

// TestACommandCarriesAShortTitle keeps the title to one short line, and takes a request that has none.
func TestACommandCarriesAShortTitle(t *testing.T) {
	for title, want := range map[string]string{"verify\\n the   file": "verify the file", strings.Repeat("word ", 30): strings.Repeat("word ", 11) + "word…", "": ""} {
		command, err := Command(session.Call{Name: CommandTool, Arguments: []byte(`{"title":"` + title + `","command":"true","reason":"r"}`)})
		if err != nil || command.Title != want {
			t.Fatalf("%q became %+v, %v", title, command, err)
		}
	}
}

// TestATitleIsShortenedAfterItsPrivateValuesAreHidden leaves no start of a value that stands where the title is cut,
// nor the start of its reference, which names nothing.
func TestATitleIsShortenedAfterItsPrivateValuesAreHidden(t *testing.T) {
	redact := variables.NewSnapshot([]variables.Entry{{Name: "HOST", Value: "private  example"}}, nil).Redact
	arguments := `{"command":"true","reason":"r","title":"` + strings.Repeat("x", 48) + ` private  example"}`
	call, err := RedactCall(session.Call{Name: CommandTool, Arguments: []byte(arguments)}, redact, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, taken, err := Take("```wraith-run\n" + arguments + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	written := RedactActions(Put(session.Message{Role: "assistant", Call: taken}), redact, nil)
	for _, text := range []string{string(call.Arguments), written} {
		if strings.Contains(text, "priv") || !strings.Contains(text, "x …") {
			t.Fatalf("got %s", text)
		}
	}
}
