package provider

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// TestAnthropicNativeCallUsesCanonicalContinuationWithoutThinkingEnvelope leaves a call wraith never answered as text,
// sends an answered one back as the tool use and tool result it was, and never sends earlier thinking back.
func TestAnthropicNativeCallUsesCanonicalContinuationWithoutThinkingEnvelope(t *testing.T) {
	t.Parallel()
	c := config.Default()
	c.Provider = "anthropic"
	profile := c.Providers[c.Provider]
	profile.ActionProtocol = "native"
	c.Providers[c.Provider] = profile
	client := New(c)
	calls := 0
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body["tools"]), "input_schema") || strings.Contains(string(body["tool_choice"]), "disable_parallel_tool_use") {
			t.Fatal("native schema missing")
		}
		if calls == 2 {
			for _, forbidden := range []string{"tool_use", "tool_result", "signature", "private thinking", "provider_id"} {
				if strings.Contains(string(body["messages"]), forbidden) {
					t.Fatalf("native history retained %q", forbidden)
				}
			}
			return response("data: " + `{"type":"content_block_delta","delta":{"type":"text_delta","text":"finished"}}` + "\n\ndata: " + `{"type":"message_stop"}` + "\n\n"), nil
		}
		var stream strings.Builder
		for _, event := range []string{
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"private thinking"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed"}}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"provider_id","name":"request_command","input":{}}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"printf "}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"ready\",\"reason\":\"check\"}"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":"also checking"}}`,
			`{"type":"content_block_stop","index":2}`,
			`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"second_id","name":"request_command","input":{}}}`,
			`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"printf second\",\"reason\":\"another check\"}"}}`,
			`{"type":"content_block_stop","index":3}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
			`{"type":"message_stop"}`,
		} {
			stream.WriteString("data: " + event + "\n\n")
		}
		return response(stream.String()), nil
	})
	request := ollama.Request{ExecutionMode: "agent", Options: ollama.Options{Predict: 2048}, Think: true}
	var drafts [][]ollama.CallDelta
	result, err := client.ChatWithRepair(t.Context(), request, func(update StreamUpdate) {
		if len(update.Chunk.Calls) != 0 {
			t.Fatal("unvalidated call was emitted")
		}
		if len(update.Chunk.Drafts) > 0 {
			drafts = append(drafts, update.Chunk.Drafts)
		}
	})
	if !reflect.DeepEqual(drafts, [][]ollama.CallDelta{
		{{Index: 0, Name: "request_command"}},
		{{Index: 0, Arguments: `{"command":"printf `}},
		{{Index: 0, Arguments: `ready","reason":"check"}`}},
		{{Index: 1, Name: "request_command"}},
		{{Index: 1, Arguments: `{"command":"printf second","reason":"another check"}`}},
	}) || len(result.Drafts) != 0 {
		t.Fatalf("drafts changed, duplicated placeholder input or used block indices: %+v", drafts)
	}
	command, decodeErr := contextual.RequestedCommand(result.Message.Content)
	if err != nil || decodeErr != nil || command == nil || command.Command != "printf ready" {
		t.Fatalf("native call failed: %+v, %v, %v", result, err, decodeErr)
	}
	if len(result.Further) != 1 {
		t.Fatalf("second call missing: %+v", result.Further)
	}
	if second, err := contextual.RequestedCommand(result.Further[0]); err != nil || second == nil || second.Command != "printf second" {
		t.Fatalf("second call changed: %+v, %v", second, err)
	}
	request.Messages = []session.Message{result.Message, {Role: "user", Content: "command completed"}}
	if _, err := client.ChatWithRepair(t.Context(), request, nil); err != nil || calls != 2 {
		t.Fatalf("canonical continuation failed: %v", err)
	}

	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		var called, answered []struct {
			Type, ID, Name string
			Content        json.RawMessage
			Input          json.RawMessage
			Answers        string `json:"tool_use_id"`
		}
		if len(body.Messages) != 3 || json.Unmarshal(body.Messages[1].Content, &called) != nil || json.Unmarshal(body.Messages[2].Content, &answered) != nil {
			t.Fatalf("an answered call is not sent as blocks: %+v", body.Messages)
		}
		if call := called[len(called)-1]; body.Messages[1].Role != "assistant" || call.Type != "tool_use" || call.Name != "request_command" || string(call.Input) != `{"command":"printf ready","reason":"check"}` ||
			body.Messages[2].Role != "user" || len(answered) != 1 || answered[0].Type != "tool_result" || answered[0].Answers != call.ID || !strings.Contains(string(answered[0].Content), `"text":"ready"`) {
			t.Errorf("the call and its answer went back as %s and %s", body.Messages[1].Content, body.Messages[2].Content)
		}
		if strings.Contains(string(body.Messages[1].Content), "signed") || strings.Contains(string(body.Messages[1].Content), "private thinking") {
			t.Error("thinking of an earlier turn was sent back")
		}
		return response("data: " + `{"type":"content_block_delta","delta":{"type":"text_delta","text":"finished"}}` + "\n\ndata: " + `{"type":"message_stop"}` + "\n\n"), nil
	})
	request.Messages = []session.Message{{Role: "user", Content: "print it"}, result.Message, {Role: "user", Automated: true, Content: "ready"}}
	if _, err := client.ChatWithRepair(t.Context(), request, nil); err != nil {
		t.Fatalf("an answered call was not continued: %v", err)
	}
}

func TestAnthropicRejectsIncompleteAndConflictingToolBlocks(t *testing.T) {
	t.Parallel()
	start := "data: " + `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"one","name":"request_command","input":{}}}` + "\n\n"
	oversize, err := json.Marshal(strings.Repeat("x", modeltool.MaxArguments+1))
	if err != nil {
		t.Fatal(err)
	}
	for _, tail := range []string{
		"",
		start,
		"data: " + `{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}` + "\n\ndata: " + `{"type":"message_stop"}` + "\n\n",
		"data: " + `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{}"}}` + "\n\n",
		"data: " + `{"type":"content_block_stop","index":1}` + "\n\ndata: " + `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"late"}}` + "\n\n",
		"data: " + `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":` + string(oversize) + `}}` + "\n\n",
		"data: " + `{"type":"message_delta","delta":{"stop_reason":"tool_use"}}` + "\n\ndata: " + `{"type":"message_stop"}` + "\n\n",
	} {
		api := &API{Config: config.DefaultProviders()["anthropic"], HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) { return response(start + tail), nil })}}
		var drafts []ollama.CallDelta
		result, err := api.Anthropic(t.Context(), ollama.Request{Tools: contextual.ActionTools("agent")}, func(chunk ollama.Response) {
			if len(chunk.Calls) != 0 {
				t.Fatal("unvalidated call was emitted")
			}
			drafts = append(drafts, chunk.Drafts...)
		})
		if err == nil || len(result.Calls) > 0 || !slices.Equal(drafts, []ollama.CallDelta{{Index: 0, Name: "request_command"}}) {
			t.Fatalf("failed stream retained actionable call or emitted rejected fragments: %v", err)
		}
	}
	api := &API{Config: config.DefaultProviders()["anthropic"], HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		return response(strings.Replace(start, `"input":{}`, `"input":{"not":"empty"}`, 1)), nil
	})}}
	result, err := api.Anthropic(t.Context(), ollama.Request{Tools: contextual.ActionTools("agent")}, func(chunk ollama.Response) {
		if len(chunk.Calls)+len(chunk.Drafts) > 0 {
			t.Fatal("invalid initial input emitted a call or draft")
		}
	})
	if err == nil || len(result.Calls) > 0 {
		t.Fatal("nonempty initial input was accepted")
	}
}
