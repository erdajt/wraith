package contextual

import (
	"errors"
	"strings"
	"testing"
)

func TestWrongActionChannelExplainsCorrectionWithoutExposingProtocol(t *testing.T) {
	t.Parallel()
	query := `{"tool":"extension","name":"lookup","arguments":{"key":"open"}}`
	_, err := RequestedCommand("```wraith-run\n" + query + "\n```")
	var protocol *ActionProtocolError
	if !errors.As(err, &protocol) || !strings.Contains(protocol.Correction(false), "fenced wraith-tool") {
		t.Fatalf("missing targeted correction: %v", err)
	}

	if strings.Contains(err.Error(), "wraith-") {
		t.Fatal("user-facing error exposed protocol")
	}

	tool, err := RequestedTool("```wraith-tool\n" + query + "\n```")
	if err != nil || tool == nil || tool.Tool != "extension" || tool.Name != "lookup" {
		t.Fatalf("corrected query rejected: %+v, %v", tool, err)
	}

	command, err := RequestedCommand("```wraith-tool\n" + query + "\n```")
	if err != nil || command != nil {
		t.Fatal("a tool request became an execution request")
	}

	_, err = RequestedTool("```wraith-tool\n{\"command\":\"printf test\",\"reason\":\"inspect\"}\n```")
	if !errors.As(err, &protocol) || !strings.Contains(protocol.Correction(false), "fenced wraith-tool block") || !strings.Contains(protocol.Correction(false), CommandTool) || strings.Contains(err.Error(), "wraith-") {
		t.Fatalf("wrong command channel not explained: %v", err)
	}
}

// TestARequestThatDoesNotFitIsToldWhatIsWrong takes a request with one closing brace too many and names what
// keeps any other from being read.
func TestARequestThatDoesNotFitIsToldWhatIsWrong(t *testing.T) {
	request, err := RequestedCommand("```wraith-run\n{\"command\":\"cat hi\",\"reason\":\"look\"}}\n```\n")
	if err != nil || request == nil || request.Command != "cat hi" {
		t.Fatalf("one closing brace too many kept the request from being taken: %v", err)
	}
	for content, want := range map[string]string{
		"```wraith-run\n{\"command\":\"cat hi\",\"reason\":\"look\"}}}\n```\n":            "2 closing braces follow it",
		"```wraith-run\n{\"command\":\"cat hi\",\"reason\":\"look\"} then\n```\n":         "nothing after its closing brace",
		"```wraith-run\n{\"command\":\"cat hi\",\"reason\":\"look\",\"to\":\"x\"}\n```\n": `"to" is not a field of the request or has a value of the wrong type. the request takes title, command, reason, background and notify`,
		"```wraith-run\n{\"command\":\"cat hi\",\"reason\":7}\n```\n":                     `"reason" is not a field`,
	} {
		if _, err := RequestedCommand(content); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", content, err)
		}
	}
}
