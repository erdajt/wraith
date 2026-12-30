package contextual

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// commandDefinition is the tool a package registers to run commands.
var commandDefinition = modeltool.Definition{Name: CommandTool, Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["command","reason"],"properties":{"title":{"type":"string"},"command":{"type":"string"},"reason":{"type":"string"},"background":{"type":"boolean"},"notify":{"type":"boolean"}}}`)}

// offering is a request that offers commands and the given tools.
func offering(t *testing.T, tools ...modeltool.Definition) ollama.Request {
	t.Helper()
	catalog, err := modeltool.NewCatalog(append(tools, commandDefinition))
	if err != nil {
		t.Fatal(err)
	}
	return ollama.Request{Offers: ollama.Offers(catalog)}
}

// askedTool is the tool request of an answer.
func askedTool(content string) (*ToolRequest, error) {
	request, _, err := requestedTool(content)
	return request, err
}

// askedCommand is the command an answer asks for.
func askedCommand(content string) (*CommandRequest, error) {
	_, call, err := Take(content)
	if err != nil || call == nil || call.Name != CommandTool {
		return nil, err
	}
	return Command(*call)
}

// storedCommand is the command a stored answer asked for.
func storedCommand(content string) (*CommandRequest, error) {
	_, call := Lift(content)
	if call == nil {
		return nil, nil
	}
	return Command(*call)
}

// commandTools is the function a model is given to ask for a command.
var commandTools = []ollama.Tool{{Function: ollama.Function{Name: CommandTool}}}

func TestNativeRequestsUseCanonicalActionValidation(t *testing.T) {
	t.Parallel()
	request := offering(t, modeltool.Definition{Name: "lookup", Parameters: json.RawMessage(`{"type":"object","required":["key"],"properties":{"key":{"type":"string"}},"additionalProperties":false}`)})
	for _, tc := range []struct {
		name, tool, arguments string
		valid                 bool
	}{
		{"command", "request_command", `{"command":"printf ready\nprintf done\t","reason":"check"}`, true},
		{"long title", "request_command", `{"title":"` + strings.Repeat("x", 90) + `","command":"true","reason":"check"}`, true},
		{"private reference", "request_command", `{"command":"printf wraith::TARGET","reason":"check"}`, true},
		{"duplicate", "request_command", `{"command":"true","command":"false","reason":"check"}`, false},
		{"unknown field", "request_command", `{"command":"true","reason":"check","execute":true}`, false},
		{"null background", "request_command", `{"command":"true","reason":"check","background":null}`, false},
		{"extension", "lookup", `{"key":"alpha"}`, true},
		{"extension arguments", "lookup", `{"key":7}`, false},
		{"removed function", "read_output", `{"tool":"poll","id":"0123456789abcdef01234567"}`, false},
		{"unknown function", "exec", `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			calls := []session.Call{{Name: tc.tool, Arguments: json.RawMessage(tc.arguments)}}
			err := CheckCalls(request, "checking", calls)
			if (err == nil) != tc.valid {
				t.Fatalf("unexpected validation: %v", err)
			}
			if !tc.valid {
				return
			}
			content := Put(session.Message{Role: "assistant", Content: "checking", Call: &calls[0]})
			text, call, err := Take(content)
			if err != nil || call == nil || call.Name != tc.tool || string(call.Arguments) != string(calls[0].Arguments) || text != "checking" || !strings.HasPrefix(DisplayContent(content), "checking") {
				t.Fatalf("a native call written as text is read as %+v beside %q: %v", call, text, err)
			}
		})
	}
}

func TestMixedOrMultipleNativeRequestsAreRejected(t *testing.T) {
	t.Parallel()
	call := session.Call{Name: "request_command", Arguments: json.RawMessage(`{"command":"true","reason":"check"}`)}
	if err := CheckCalls(ollama.Request{}, "", []session.Call{call}); err == nil {
		t.Fatal("accepted a call of a request that offers nothing")
	}
	if err := CheckCalls(offering(t), "two", []session.Call{call, {Name: call.Name, Arguments: json.RawMessage(`{"command":""}`)}}); err == nil {
		t.Fatal("accepted an invalid call behind a valid one")
	}
	for i, content := range []string{"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{}}\n```", "```text\nwraith-tool {\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{}}\n```", string(call.Arguments), "```wraith-run\n{\n\"command\":\"true\",\n\"reason\":\"check\"\n}\n```", "```sh\nprintf ready", "~~~text\nexample", "````markdown\nexample"} {
		if err := CheckCalls(offering(t), content, []session.Call{call}); err == nil || strings.Contains(err.Error(), "mix") != (i < 4) {
			t.Fatalf("mixed actions are told %v: %s", err, content)
		}
	}
}

func TestCommandNotificationSurvivesTextNativeAndReplay(t *testing.T) {
	request := offering(t)
	for _, value := range []string{"", "true", "false", "null", `"true"`} {
		body := `{"command":"true","reason":"check"`
		if value != "" {
			body += `,"notify":` + value
		}
		body += "}"
		valid := value == "" || value == "true" || value == "false"
		text := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":" + body + "}\n```"
		asked, textErr := askedCommand(text)
		native := []session.Call{{ID: "call_a", Name: "request_command", Arguments: json.RawMessage(body)}}
		nativeErr := CheckCalls(request, "", native)
		if (textErr == nil) != valid || (nativeErr == nil) != valid {
			t.Fatalf("notify=%s validation mismatch: %v, %v", value, textErr, nativeErr)
		}
		if !valid {
			continue
		}
		if asked == nil || asked.Notify != (value == "true") {
			t.Fatalf("text request lost notification: %+v", asked)
		}
		replayed := NativeHistory([]session.Message{{Role: "assistant", Call: &native[0]}, {Role: "user", Automated: true, Call: &session.Call{ID: "call_a"}, Content: "done"}}, commandTools)
		var got CommandRequest
		if replayed[0].Call == nil || json.Unmarshal(replayed[0].Call.Arguments, &got) != nil || got.Notify != asked.Notify {
			t.Fatalf("native replay lost notification: %+v", replayed)
		}
	}
}

// TestNativeHistoryShowsOnlyAnsweredRequestsAsCalls leaves a request as text when wraith did not answer it, when
// its function is not offered now, and when it is an example inside another block.
func TestNativeHistoryShowsOnlyAnsweredRequestsAsCalls(t *testing.T) {
	run := "looking.\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"id\",\"reason\":\"look\"}}\n```\n"
	tool := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"agent\",\"arguments\":{\"prompt\":\"p\"}}\n```\n"
	shown := "an example:\n\n````text\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"id\",\"reason\":\"look\"}}\n```\n````\n"
	answer := session.Message{Role: "user", Automated: true, Content: "done"}
	messages := []session.Message{
		{Role: "assistant", Content: run}, answer,
		{Role: "assistant", Content: tool}, answer,
		{Role: "assistant", Content: shown}, answer,
		{Role: "assistant", Content: run}, {Role: "user", Content: "stop"},
	}
	out := NativeHistory(messages, commandTools)
	if out[0].Call == nil || out[0].Call.Name != "request_command" || out[0].Content != "looking." || string(out[0].Call.Arguments) != `{"command":"id","reason":"look"}` {
		t.Fatalf("an answered command request is not a call: %+v", out[0])
	}
	if out[1].Role != "tool" || out[1].Call == nil || out[1].Call.ID != out[0].Call.ID || out[1].Content != "done" {
		t.Fatalf("the answer is not the call's result: %+v", out[1])
	}
	for _, i := range []int{2, 3, 4, 5, 6, 7} {
		if out[i].Call != nil || out[i].Role == "tool" || out[i].Content != messages[i].Content {
			t.Fatalf("message %d was changed: %+v", i, out[i])
		}
	}
	if messages[0].Call != nil || messages[1].Role != "user" {
		t.Fatal("the messages given were changed in place")
	}
}
