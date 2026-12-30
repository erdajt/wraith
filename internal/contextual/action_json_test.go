package contextual

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
)

// TestAWrongRequestIsToldHowToMakeTheCall names the block and the tool, and none of the format to the user.
func TestAWrongRequestIsToldHowToMakeTheCall(t *testing.T) {
	t.Parallel()
	_, err := askedTool("```wraith-tool\n{\"command\":\"printf test\",\"reason\":\"inspect\"}\n```")
	var protocol *ActionProtocolError
	if !errors.As(err, &protocol) || !strings.Contains(protocol.Correction(false), "fenced wraith-tool block") || strings.Contains(err.Error(), "wraith-") {
		t.Fatalf("a block without its tool is told %v", err)
	}

	offers := offering(t).Offers
	written := json.RawMessage(`{"type":"object","required":["path","content"],"properties":{"path":{"type":"string"},"content":{"type":"string"}}}`)
	alike := offering(t, modeltool.Definition{Name: "write", Description: "write", Parameters: written}, modeltool.Definition{Name: "keep", Description: "keep", Parameters: written})
	if err := UnclearIntent(`{"path":"notes","content":"x"}`, alike.Offers); err != nil {
		t.Errorf("an object two tools take is told %v", err)
	}
	single := json.RawMessage(`{"type":"object","required":["question"],"properties":{"question":{"type":"string"}}}`)
	if err := UnclearIntent(`{"question":"why?"}`, offering(t, modeltool.Definition{Name: "ask", Description: "ask", Parameters: single}).Offers); err != nil {
		t.Errorf("an object with the one field of a tool is told %v", err)
	}
	for object, want := range map[string]string{
		`{"command":"id","reason":"look"}`:          CommandTool,
		`{"command":"id"}`:                          "",
		`{"command":"id","reason":"look","to":"x"}`: "",
		`{"command":"id <host>","reason":"look"}`:   "",
	} {
		err := UnclearIntent("I could run:\n"+object, offers)
		if want == "" && err == nil {
			continue
		}
		if !errors.As(err, &protocol) || protocol.Tool != want || !strings.Contains(protocol.Correction(true), "call "+want+" as a function") || !strings.Contains(protocol.Correction(false), `"name":"`+want+`"`) {
			t.Errorf("%s is told %v", object, err)
		}
	}
}

// TestARequestThatDoesNotFitIsToldWhatIsWrong takes a request with one closing brace too many and names what
// keeps any other from being read.
func TestARequestThatDoesNotFitIsToldWhatIsWrong(t *testing.T) {
	request, err := askedCommand("```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"cat hi\",\"reason\":\"look\"}}}\n```\n")
	if err != nil || request == nil || request.Command != "cat hi" {
		t.Fatalf("one closing brace too many kept the request from being taken: %v", err)
	}
	for content, want := range map[string]string{
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"cat hi\",\"reason\":\"look\"}}}}\n```\n":            "2 closing braces follow it",
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"cat hi\",\"reason\":\"look\"}} then\n```\n":         "nothing after its closing brace",
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"cat hi\",\"reason\":\"look\",\"to\":\"x\"}}\n```\n": `"to" is not a field of the request or has a value of the wrong type. the request takes title, command, reason, background and notify`,
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"cat hi\",\"reason\":7}}\n```\n":                     `"reason" is not a field`,
	} {
		if _, err := askedCommand(content); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", content, err)
		}
	}
}
