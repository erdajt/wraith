package provider

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

func TestResponsesCallIdentityAndCompletion(t *testing.T) {
	client := signedIn(t, true)
	start := `{"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"request_command","arguments":""}}`
	delta := `{"type":"response.function_call_arguments.delta","output_index":2,"item_id":"fc_1","delta":"{\"command\":\"true\",\"reason\":\"test\"}"}`
	argsDone := `{"type":"response.function_call_arguments.done","output_index":2,"item_id":"fc_1","arguments":"{\"command\":\"true\",\"reason\":\"test\"}"}`
	done := `{"type":"response.output_item.done","output_index":2,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"request_command","arguments":"{\"command\":\"true\",\"reason\":\"test\"}"}}`
	complete := `{"type":"response.completed","response":{"status":"completed"}}`
	cutoff := `{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`
	second := strings.NewReplacer(`"output_index":2`, `"output_index":4`, `"fc_1"`, `"fc_2"`, `"call_1"`, `"call_2"`, `\"true\"`, `\"false\"`)
	legacy := strings.NewReplacer(`"output_index":2,`, "", `"id":"fc_1",`, "").Replace(done)
	large, err := json.Marshal(strings.Repeat("x", modeltool.MaxArguments+1))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		events []string
		valid  bool
		drafts int
	}{
		{"interleaved", []string{start, second.Replace(start), second.Replace(delta), delta, second.Replace(done), done, complete}, true, 4},
		{"legacy", []string{legacy, second.Replace(legacy), complete}, true, 2},
		{"unknown item", []string{delta}, false, 0},
		{"changed id", []string{start, strings.Replace(delta, `"fc_1"`, `"fc_2"`, 1)}, false, 1},
		{"changed index", []string{start, strings.Replace(delta, `"output_index":2`, `"output_index":3`, 1)}, false, 1},
		{"changed call id", []string{start, strings.Replace(done, `"call_1"`, `"call_2"`, 1)}, false, 1},
		{"partial legacy identity", []string{start, legacy}, false, 1},
		{"duplicate legacy", []string{legacy, legacy}, false, 1},
		{"changed final", []string{start, delta, strings.Replace(done, `\"true\"`, `\"false\"`, 1)}, false, 2},
		{"extended finalized args", []string{start, argsDone, strings.Replace(done, `test\"}"`, `test\"} "`, 1)}, false, 2},
		{"duplicate args done", []string{start, argsDone, argsDone}, false, 2},
		{"late args", []string{start, argsDone, delta}, false, 2},
		{"duplicate item", []string{start, done, done}, false, 2},
		{"unclosed item", []string{start, delta, complete}, false, 2},
		{"cutoff", []string{start, delta, cutoff}, false, 2},
		{"oversize", []string{start, `{"type":"response.function_call_arguments.delta","output_index":2,"item_id":"fc_1","delta":` + string(large) + `}`}, false, 1},
		{"missing index", []string{strings.Replace(start, `"output_index":2,`, "", 1)}, false, 0},
		{"null index", []string{strings.Replace(legacy, `"item":`, `"output_index":null,"item":`, 1)}, false, 0},
		{"wrong index type", []string{strings.Replace(start, `"output_index":2`, `"output_index":"2"`, 1)}, false, 0},
		{"negative index", []string{strings.Replace(start, `"output_index":2`, `"output_index":-1`, 1)}, false, 0},
		{"missing final arguments", []string{start, strings.NewReplacer("response.output_item.added", "response.output_item.done", `,"arguments":""`, "").Replace(start)}, false, 1},
		{"object final arguments", []string{start, strings.NewReplacer("response.output_item.added", "response.output_item.done", `"arguments":""`, `"arguments":{}`).Replace(start)}, false, 1},
		{"null item id", []string{strings.Replace(legacy, `"item":{`, `"item":{"id":null,`, 1)}, false, 0},
		{"numeric item id", []string{strings.Replace(start, `"id":"fc_1"`, `"id":1`, 1)}, false, 0},
		{"numeric arguments", []string{start, strings.Replace(argsDone, `"arguments":"{\"command\":\"true\",\"reason\":\"test\"}"`, `"arguments":4`, 1)}, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := slices.Clone(tc.events)
			if !tc.valid && tc.name != "cutoff" && tc.name != "unclosed item" {
				if tc.name != "duplicate legacy" {
					events = append(events, done)
				}
				events = append(events, complete)
			}
			client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				return response("data: " + strings.Join(events, "\n\ndata: ") + "\n\n"), nil
			})
			var drafts []ollama.CallDelta
			result, err := client.api().Responses(t.Context(), ollama.Request{Tools: contextual.ActionTools("agent")}, func(chunk ollama.Response) {
				if len(chunk.Calls) > 0 {
					t.Fatal("unvalidated call was emitted")
				}
				drafts = append(drafts, chunk.Drafts...)
			})
			if (err == nil) != tc.valid || len(drafts) != tc.drafts || len(result.Drafts) > 0 || !tc.valid && len(result.Calls) > 0 {
				t.Fatalf("calls=%d drafts=%d reason=%s err=%v", len(result.Calls), len(drafts), result.Reason, err)
			}
			if tc.valid {
				if len(result.Calls) != 2 || result.Calls[0].Name != "request_command" || result.Calls[1].Name != "request_command" || string(result.Calls[0].Arguments) != `{"command":"true","reason":"test"}` || string(result.Calls[1].Arguments) != `{"command":"false","reason":"test"}` {
					t.Fatalf("same-name calls lost start order: %+v", result.Calls)
				}
				var reconstructed [2]ollama.CallDelta
				for _, draft := range drafts {
					if draft.Index < 0 || draft.Index >= len(reconstructed) {
						t.Fatalf("invalid draft ordinal: %d", draft.Index)
					}
					reconstructed[draft.Index].Name += draft.Name
					reconstructed[draft.Index].Arguments += draft.Arguments
				}
				if !slices.Equal(reconstructed[:], []ollama.CallDelta{{Name: result.Calls[0].Name, Arguments: string(result.Calls[0].Arguments)}, {Name: result.Calls[1].Name, Arguments: string(result.Calls[1].Arguments)}}) {
					t.Fatalf("preview differed from final calls: %+v", reconstructed)
				}
			} else if tc.name == "cutoff" && !cutShort(result, err) {
				t.Fatalf("cutoff would trigger repair: %v", err)
			}
		})
	}
}
