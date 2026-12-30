package provider

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestAmbiguousCommandRepairRequiresModelToChooseIntent(t *testing.T) {
	t.Parallel()
	object := `{"command":"printf ready","reason":"check output"}`
	for _, malformed := range []string{object, "the object is\n```json\n" + object + "\n```", "```wraith-run\n{\n\"command\":\"printf ready\",\n\"reason\":\"check output\"\n}\n```", "```wraith-run\n" + object + "\n```\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":" + object + "}\n```", "```text\nwraith-tool {\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":" + object + "}\n```", "```sh\nwraith-tool {\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":" + object + "}\n```"} {
		for _, execute := range []bool{false, true} {
			t.Run(malformed+"/"+map[bool]string{false: "example", true: "execution"}[execute], func(t *testing.T) {
				t.Parallel()
				client := New(config.Default())
				calls, retries := 0, 0
				client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
					calls++
					var req ollama.Request
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Fatal(err)
					}
					content := malformed
					if calls > 1 {
						feedback := req.Messages[len(req.Messages)-1].Content
						if !strings.Contains(feedback, "fenced wraith-tool block") || strings.HasPrefix(malformed, "{") && !strings.Contains(feedback, "If you meant only to show an example, write the same answer again") {
							t.Fatal("repair must preserve both possible intents")
						}
						content = "```sh\nprintf ready\n```"
						if execute {
							content = "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":" + object + "}\n```"
						}
					}
					data, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}})
					return response(string(data)), nil
				})
				result, err := client.ChatWithRepair(t.Context(), ollama.Request{Offers: offers(nil)}, func(update StreamUpdate) {
					if update.Retry > 0 {
						retries++
						if _, call, _ := contextual.Take(update.Rejected.Content); call != nil {
							t.Fatal("rejected answer became actionable")
						}
					}
				})
				request, decodeErr := asked(result)
				if err != nil || decodeErr != nil || calls != 2 || retries != 1 || (request != nil) != execute {
					t.Fatalf("intent repair failed: calls=%d retries=%d request=%+v err=%v decode=%v", calls, retries, request, err, decodeErr)
				}
			})
		}
	}
}

func TestExamplesAndNonAgentRequestsDoNotTriggerIntentRepair(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, content string
		request       ollama.Request
	}{
		{"shell", "```sh\nprintf ready\n```", ollama.Request{Offers: offers(nil)}},
		{"placeholder", "```json\n{\"command\":\"curl <TARGET>\",\"reason\":\"example\"}\n```", ollama.Request{Offers: offers(nil)}},
		{"placeholder in a fence", "```text\nwraith-tool {\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"curl {{TARGET}}\",\"reason\":\"example\"}}\n```\n", ollama.Request{Offers: offers(nil)}},
		{"arguments in the middle", "write it as\n```json\n{\"command\":\"printf ready\",\"reason\":\"example\"}\n```\nand save the file.", ollama.Request{Offers: offers(nil)}},
		{"no commands offered", `{"command":"printf ready","reason":"example"}`, ollama.Request{Offers: ollama.Offers(recordedTools(t))}},
		{"nothing offered", `{"command":"printf ready","reason":"example"}`, ollama.Request{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := New(config.Default())
			calls := 0
			client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				calls++
				data, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: tc.content}})
				return response(string(data)), nil
			})
			result, err := client.ChatWithRepair(t.Context(), tc.request, nil)
			if err != nil || calls != 1 || result.Message.Content != tc.content {
				t.Fatalf("unexpected repair: calls=%d err=%v content=%q", calls, err, result.Message.Content)
			}
		})
	}
}

// TestAnObjectWrittenAgainIsTheAnswer asks once whether an answer that ends with the arguments of a tool meant a
// request.
func TestAnObjectWrittenAgainIsTheAnswer(t *testing.T) {
	t.Parallel()
	client := New(config.Default())
	calls, content := 0, "```json\n{\"command\":\"printf ready\",\"reason\":\"example\"}\n```"
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		data, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}})
		return response(string(data)), nil
	})
	result, err := client.ChatWithRepair(t.Context(), ollama.Request{Offers: offers(nil)}, nil)
	if err != nil || calls != 2 || len(result.Calls) != 0 || result.Message.Content != content {
		t.Fatalf("the answer was not taken as it was meant: calls=%d err=%v %+v", calls, err, result)
	}
}

// TestBareToolObjectIsSentBackForItsRequestBlock gives a model that forgot the fence one chance to request the tool.
func TestBareToolObjectIsSentBackForItsRequestBlock(t *testing.T) {
	t.Parallel()
	object := `{"tool":"extension","name":"inspect","arguments":{"path":"notes"}}`
	client, tools := extensionClient(t)
	calls := 0
	bare := []string{object, "```text\nwraith-tool " + object + "\n```", `{"tool":"agent","arguments":{"prompt":"look"}}`}
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		var req ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		content := bare[min(calls, len(bare))-1]
		if calls > len(bare) {
			if feedback := req.Messages[len(req.Messages)-1].Content; !strings.Contains(feedback, "fenced wraith-tool block") {
				t.Fatalf("the repair did not name the request block: %q", feedback)
			}
			content = "```wraith-tool\n" + object + "\n```"
		}
		data, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}})
		return response(string(data)), nil
	})
	result, err := client.ChatWithRepair(t.Context(), ollama.Request{Offers: tools}, nil)
	if err != nil || calls != 4 || len(result.Calls) != 1 || result.Calls[0].Name != "inspect" {
		t.Fatalf("the bare tool object was not repaired: calls=%d result=%+v err=%v", calls, result, err)
	}
}
