package provider

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// TestOllamaNativeActionContinuesWithItsCallAndResult stores a native call as text and sends it back as the call
// it was, followed by wraith's answer as the tool's result, with private values kept out of both.
func TestOllamaNativeActionContinuesWithItsCallAndResult(t *testing.T) {
	t.Parallel()
	client := New(config.Default())
	client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "private.example"}}, nil)
	request := ollama.Request{Capabilities: []string{"tools"}, Offers: offers(nil), Policy: contextual.Policy("agent"), Messages: []session.Message{{Role: "user", Content: "inspect private.example"}}}
	calls := 0
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if len(body["tools"]) == 0 || strings.Contains(string(body["messages"]), "private.example") {
			t.Fatal("missing tools or private value leaked")
		}
		if calls == 2 {
			var messages []struct {
				Role, Content string
				Tool          string `json:"tool_name"`
				Calls         []struct {
					Function struct {
						Name      string
						Arguments map[string]any
					}
				} `json:"tool_calls"`
			}
			if err := json.Unmarshal(body["messages"], &messages); err != nil || len(messages) != 6 {
				t.Fatalf("history: %v %s", err, body["messages"])
			}
			called, result := messages[2], messages[3]
			if len(called.Calls) != 1 || called.Calls[0].Function.Name != "request_command" || called.Calls[0].Function.Arguments["command"] != "printf wraith::TARGET" || strings.Contains(called.Content, "wraith-run") {
				t.Fatalf("the call was not sent back as a call: %+v", called)
			}
			if result.Role != "tool" || result.Tool != "request_command" || !strings.Contains(result.Content, "completed") {
				t.Fatalf("wraith's answer was not sent as the tool's result: %+v", result)
			}
			if len(messages[4].Calls) != 0 || !strings.Contains(messages[4].Content, "wraith-tool") || messages[5].Role != "user" {
				t.Fatalf("a request wraith never answered was made a call without a result: %+v", messages[4])
			}
			if strings.Contains(string(body["messages"]), "internal thinking") || !strings.Contains(messages[0].Content, contextual.NativePolicy("agent", true)) {
				t.Fatal("the history keeps thinking or the instructions do not say how earlier calls are shown")
			}
			return response(`{"done":true,"done_reason":"stop","message":{"content":"finished"}}`), nil
		}
		return response(`{"message":{"thinking":"internal thinking"}}
{"message":{"tool_calls":[{"function":{"name":"request_command","arguments":{"command":"printf wraith::TARGET","reason":"check output"}}}]}}
{"done":true,"done_reason":"stop"}`), nil
	})
	var streamed strings.Builder
	var drafts []ollama.CallDelta
	result, err := client.ChatWithRepair(t.Context(), request, func(update StreamUpdate) {
		streamed.WriteString(update.Chunk.Message.Content)
		drafts = append(drafts, update.Chunk.Drafts...)
	})
	if !slices.Equal(drafts, []ollama.CallDelta{{Index: 0, Name: "request_command", Arguments: `{"command":"printf wraith::TARGET","reason":"check output"}`}}) || len(result.Drafts) > 0 {
		t.Fatalf("available native arguments were not previewed exactly once: %+v", drafts)
	}
	command, decodeErr := asked(result)
	if err != nil || decodeErr != nil || command == nil || command.Command != "printf wraith::TARGET" || streamed.String() != "" || result.Message.Content != "" || len(result.Calls) != 1 || string(result.Calls[0].Arguments) != `{"command":"printf wraith::TARGET","reason":"check output"}` {
		t.Fatalf("native approval request failed: %+v, %v, %v", result, err, decodeErr)
	}
	request.Messages = append(request.Messages, kept(result), session.Message{Role: "user", Automated: true, Content: "command completed: private.example", Call: &session.Call{ID: "call_kept"}}, session.Message{Role: "assistant", Content: "```wraith-run\n{\"command\":\"id\",\"reason\":\"never answered\"}\n```"}, session.Message{Role: "user", Content: "stop"})
	if _, err := client.ChatWithRepair(t.Context(), request, nil); err != nil || calls != 2 {
		t.Fatalf("canonical continuation failed: %v", err)
	}
}

func TestNativeActionFailuresUseBoundedRepair(t *testing.T) {
	t.Parallel()
	for _, arguments := range []string{`{"command":"printf wraith::MISSING","reason":"check"}`, `{"command":"true","reason":"check","extra":true}`} {
		client := New(config.Default())
		calls, retries := 0, 0
		var order []int
		client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++
			return response(`{"message":{"tool_calls":[{"function":{"name":"request_command","arguments":` + arguments + `}}]}}` + "\n" + `{"done":true,"done_reason":"stop"}`), nil
		})
		result, err := client.ChatWithRepair(t.Context(), ollama.Request{Capabilities: []string{"tools"}, Offers: offers(nil), Policy: contextual.Policy("agent")}, func(update StreamUpdate) {
			if update.Retry > 0 {
				retries++
				order = append(order, update.Retry)
			}
			for _, draft := range update.Chunk.Drafts {
				if draft.Index != 0 || draft.Name != "request_command" || draft.Arguments != arguments {
					t.Fatalf("repaired native draft changed: %+v", draft)
				}
				order = append(order, 0)
			}
		})
		if err == nil || calls != 4 || retries != 3 || !result.Message.Interrupted || len(result.Calls)+len(result.Drafts) > 0 || !slices.Equal(order, []int{0, 1, 0, 2, 0, 3, 0}) {
			t.Fatalf("invalid native request escaped repair bounds: calls=%d retries=%d result=%+v err=%v", calls, retries, result, err)
		}
	}
}
