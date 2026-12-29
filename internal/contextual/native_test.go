package contextual

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// offering is a request in a mode with the tools of a catalog; with no mode it offers nothing.
func offering(mode string, catalog *modeltool.Catalog) ollama.Request {
	if mode == "" {
		return ollama.Request{}
	}
	return ollama.Request{Offers: append([]ollama.Offer{CommandOffer()}, ollama.Offers(catalog)...), OneCall: mode == "blocks"}
}

// commandTools is the function a model is given to ask for a command.
var commandTools = []ollama.Tool{{Function: ollama.Function{Name: CommandTool}}}

// TestALongTitleIsShortened keeps the title of a native command within what a row can show.
func TestALongTitleIsShortened(t *testing.T) {
	calls := []session.Call{{Name: CommandTool, Arguments: []byte(`{"title":"` + strings.Repeat("x", 2*maxTitle) + `","command":"ls","reason":"look"}`)}}
	if err := CheckCalls(offering("agent", nil), "", calls); err != nil {
		t.Fatal(err)
	}
	if command, err := Command(calls[0]); err != nil || len([]rune(command.Title)) != maxTitle {
		t.Fatalf("%+v, %v", command, err)
	}
	if strings.Contains(string(calls[0].Arguments), strings.Repeat("x", maxTitle)) {
		t.Fatal("the long title is kept in the call")
	}
}

func TestNativeRequestsUseCanonicalActionValidation(t *testing.T) {
	t.Parallel()
	catalog, err := modeltool.NewCatalog([]modeltool.Definition{{Name: "lookup", Parameters: json.RawMessage(`{"type":"object","required":["key"],"properties":{"key":{"type":"string"}},"additionalProperties":false}`)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, mode, tool, arguments string
		valid                       bool
	}{
		{"command", "agent", "request_command", `{"command":"printf ready\nprintf done\t","reason":"check"}`, true},
		{"block request", "blocks", "request_command", `{"command":"true","reason":"check"}`, true},
		{"private reference", "agent", "request_command", `{"command":"printf wraith::TARGET","reason":"check"}`, true},
		{"placeholder", "agent", "request_command", `{"command":"curl <TARGET>","reason":"check"}`, false},
		{"duplicate", "agent", "request_command", `{"command":"true","command":"false","reason":"check"}`, false},
		{"unknown field", "agent", "request_command", `{"command":"true","reason":"check","execute":true}`, false},
		{"null background", "agent", "request_command", `{"command":"true","reason":"check","background":null}`, false},
		{"control", "agent", "request_command", `{"command":"printf \u001b","reason":"check"}`, false},
		{"extension", "agent", "lookup", `{"key":"alpha"}`, true},
		{"extension arguments", "agent", "lookup", `{"key":7}`, false},
		{"extension in blocks", "blocks", "lookup", `{"key":"alpha"}`, true},
		{"extension with no mode", "", "lookup", `{"key":"alpha"}`, false},
		{"removed function", "agent", "read_output", `{"tool":"poll","id":"0123456789abcdef01234567"}`, false},
		{"unknown function", "agent", "exec", `{}`, false},
		{"no mode", "", "request_command", `{"command":"true","reason":"check"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			calls := []session.Call{{Name: tc.tool, Arguments: json.RawMessage(tc.arguments)}}
			err := CheckCalls(offering(tc.mode, catalog), "checking", calls)
			if (err == nil) != tc.valid {
				t.Fatalf("unexpected validation: %v", err)
			}
			if !tc.valid {
				return
			}
			content := Put(session.Message{Role: "assistant", Content: "checking", Call: &calls[0]})
			if tc.tool == "request_command" {
				request, err := RequestedCommand(content)
				if err != nil || request == nil || !strings.HasPrefix(DisplayContent(content), "checking") {
					t.Fatal("native command did not enter the existing approval format")
				}
			} else if request, err := RequestedTool(content); err != nil || request == nil {
				t.Fatal("native tool call did not enter the existing request format")
			}
		})
	}
}

func TestMixedOrMultipleNativeRequestsAreRejected(t *testing.T) {
	t.Parallel()
	call := session.Call{Name: "request_command", Arguments: json.RawMessage(`{"command":"true","reason":"check"}`)}
	if err := CheckCalls(offering("blocks", nil), "", []session.Call{call, call}); err == nil {
		t.Fatal("accepted several calls outside agent mode")
	}
	if err := CheckCalls(offering("agent", nil), "two", []session.Call{call, {Name: call.Name, Arguments: json.RawMessage(`{"command":""}`)}}); err == nil {
		t.Fatal("accepted an invalid call behind a valid one")
	}
	for _, content := range []string{"```wraith-run\n{}\n```", "```text\nwraith-run {}\n```", string(call.Arguments), "```sh\nprintf ready", "~~~text\nexample", "````markdown\nexample"} {
		if err := CheckCalls(offering("agent", nil), content, []session.Call{call}); err == nil {
			t.Fatal("accepted mixed actions")
		}
	}
}

func TestCommandNotificationSurvivesTextNativeAndReplay(t *testing.T) {
	for _, mode := range []string{"agent", "blocks"} {
		schema, err := modeltool.Compile(CommandOffer().Parameters)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{"", "true", "false", "null", `"true"`} {
			body := `{"command":"true","reason":"check"`
			if value != "" {
				body += `,"notify":` + value
			}
			body += "}"
			valid := value == "" || value == "true" || value == "false"
			text := OneFence("```json\n" + body + "\n```")
			request, textErr := RequestedCommand(text)
			native := []session.Call{{ID: "call_a", Name: "request_command", Arguments: json.RawMessage(body)}}
			nativeErr := CheckCalls(offering(mode, nil), "", native)
			if (schema.Validate([]byte(body)) == nil) != valid || (textErr == nil) != valid || (nativeErr == nil) != valid {
				t.Fatalf("%s notify=%s validation mismatch: %v, %v", mode, value, textErr, nativeErr)
			}
			if !valid {
				continue
			}
			if request == nil || request.Notify != (value == "true") {
				t.Fatalf("text request lost notification: %+v", request)
			}
			replayed := NativeHistory([]session.Message{{Role: "assistant", Call: &native[0]}, {Role: "user", Automated: true, Call: &session.Call{ID: "call_a"}, Content: "done"}}, commandTools)
			var got CommandRequest
			if replayed[0].Call == nil || json.Unmarshal(replayed[0].Call.Arguments, &got) != nil || got.Notify != request.Notify {
				t.Fatalf("native replay lost notification: %+v", replayed)
			}
		}
	}
}

// TestNativeHistoryShowsOnlyAnsweredRequestsAsCalls leaves a request as text when wraith did not answer it, when
// its function is not offered now, and when it is an example inside another block.
func TestNativeHistoryShowsOnlyAnsweredRequestsAsCalls(t *testing.T) {
	run := "looking.\n\n```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```\n"
	tool := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"agent\",\"arguments\":{\"prompt\":\"p\"}}\n```\n"
	shown := "an example:\n\n````text\n```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```\n````\n"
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
