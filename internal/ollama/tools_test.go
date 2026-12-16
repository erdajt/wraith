package ollama

import (
	"reflect"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
)

func TestNativeCallsRequireSuccessfulCompletion(t *testing.T) {
	t.Parallel()
	call := `{"message":{"tool_calls":[{"function":{"name":"request_command","arguments":{"command":"printf ready","reason":"check"}}}]}}` + "\n"
	request := Request{Tools: []Tool{{Type: "function"}}}
	final := `{"done":true,"done_reason":"stop","message":{"tool_calls":[{"function":{"name":"request_command","arguments":{"command":"two"}}},{"function":{"name":"request_command","arguments":{"command":"three"}}}]}}`
	var drafts [][]CallDelta
	result, err := fixture(call+final, 200).Chat(t.Context(), request, func(chunk Response) {
		if len(chunk.Calls) > 0 || strings.Contains(chunk.Message.Content, "printf") {
			t.Fatal("executable call or arguments emitted as prose before validation")
		}
		if len(chunk.Drafts) > 0 {
			drafts = append(drafts, chunk.Drafts)
		}
	})
	if err != nil || len(result.Calls) != 3 || len(result.Drafts) != 0 || result.Calls[0].Name != "request_command" {
		t.Fatalf("native call lost: %+v, %v", result, err)
	}
	for _, call := range result.Calls {
		call.Arguments[0] = '['
	}
	if !reflect.DeepEqual(drafts, [][]CallDelta{
		{{Index: 0, Name: "request_command", Arguments: `{"command":"printf ready","reason":"check"}`}},
		{{Index: 1, Name: "request_command", Arguments: `{"command":"two"}`}, {Index: 2, Name: "request_command", Arguments: `{"command":"three"}`}},
	}) {
		t.Fatalf("drafts aliased final arguments or lost order: %+v", drafts)
	}
	for _, body := range []string{call, strings.Repeat(call, MaxCalls+1) + `{"done":true,"done_reason":"stop"}`, call + strings.Replace(final, `"stop"`, `"length"`, 1), call + `{"error":"failed"}`} {
		result, err := fixture(body, 200).Chat(t.Context(), request, func(chunk Response) {
			if len(chunk.Calls) > 0 {
				t.Fatal("failed stream emitted executable calls")
			}
		})
		if err == nil || len(result.Calls)+len(result.Drafts) > 0 {
			t.Fatal("failed stream retained actionable calls or replayed drafts")
		}
	}
	if _, err := fixture(call+`{"done":true,"done_reason":"stop"}`, 200).Chat(t.Context(), Request{}, nil); err == nil {
		t.Fatal("unadvertised native call accepted")
	}
	oversize := strings.Replace(call, "printf ready", strings.Repeat("x", modeltool.MaxArguments), 1)
	if _, err := fixture(oversize+final, 200).Chat(t.Context(), request, func(chunk Response) {
		if len(chunk.Drafts) > 0 {
			t.Fatal("oversized arguments were emitted")
		}
	}); err == nil {
		t.Fatal("oversized arguments were accepted")
	}
}
