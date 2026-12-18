package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// missingRequest asks for a command that names a variable nobody set.
const missingRequest = "```wraith-run\n{\"title\":\"scan the host\",\"command\":\"nmap wraith::MISSING\",\"reason\":\"find open ports\"}\n```"

// missingStream is an ollama reply that makes that request.
func missingStream() string {
	data, _ := json.Marshal(ollama.Response{Message: session.Message{Role: "assistant", Content: missingRequest}})
	return string(data) + "\n{\"done\":true}\n"
}

// TestAnUnknownNameInProseIsLeftAsWritten spends no second answer on a reply that only mentions a name no variable has.
func TestAnUnknownNameInProseIsLeftAsWritten(t *testing.T) {
	t.Parallel()
	client := New(config.Default())
	calls := 0
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		return response("{\"message\":{\"role\":\"assistant\",\"content\":\"wraith::MISSING is not set, which host do you mean?\"}}\n{\"done\":true}\n"), nil
	})
	result, err := client.ChatWithRepair(t.Context(), ollama.Request{}, nil)
	if err != nil || calls != 1 || !strings.Contains(result.Message.Content, "wraith::MISSING is not set") {
		t.Fatalf("a mention of an unknown name was not left as written: calls=%d result=%q err=%v", calls, result.Message.Content, err)
	}
}

func TestRepairStreamsReplacementsAndExplainsRejection(t *testing.T) {
	t.Parallel()
	client := New(config.Default())
	client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "private.example"}}, nil)
	calls, retries := 0, 0
	var streamed strings.Builder
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}

		if strings.Contains(string(body), "private.example") {
			t.Fatal("private value transmitted")
		}

		if calls > 1 && !strings.Contains(string(body), "there is no variable MISSING: the only variables are wraith::TARGET") {
			t.Fatal("repair omitted the failure or the variables there are")
		}

		chunks := []string{missingRequest}
		if calls > 1 {
			chunks = []string{"inspect ", "wraith:", ":TARGET", " now"}
		}

		var out strings.Builder
		for _, text := range chunks {
			data, _ := json.Marshal(ollama.Response{Message: session.Message{Role: "assistant", Content: text}})
			fmt.Fprintln(&out, string(data))
		}

		fmt.Fprintln(&out, `{"done":true,"message":{"role":"assistant"}}`)
		return response(out.String()), nil
	})
	result, err := client.ChatWithRepair(t.Context(), ollama.Request{PrivateInventory: true}, func(update StreamUpdate) {
		if update.Retry > 0 {
			if update.Reconciled {
				t.Fatal("retry was marked as reconciled content")
			}
			retries++
			streamed.Reset()
			return
		}

		streamed.WriteString(update.Chunk.Message.Content)

		if strings.HasSuffix(streamed.String(), "wraith:") {
			t.Fatal("incomplete marker emitted")
		}
	})
	if err != nil || calls != 2 || retries != 1 || result.Message.Content != "inspect wraith::TARGET now" || streamed.String() != result.Message.Content {
		t.Fatalf("repair failed: calls=%d retries=%d result=%q streamed=%q err=%v", calls, retries, result.Message.Content, streamed.String(), err)
	}
}

func TestRepairReconciliationIncludesWithheldProse(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, text, reason, ordinary, tail string
	}{
		{"plain", "ready.", "stop", "ready.", ""},
		{"reference", "inspect wraith::TARGET", "stop", "inspect ", "wraith::TARGET"},
		{"cutoff", "inspect wraith::TARGET", "length", "inspect ", "wraith::TARGET"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := New(config.Default())
			client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "private.example"}}, nil)
			calls, tails := 0, 0
			client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				calls++
				chunk, err := json.Marshal(ollama.Response{Message: session.Message{Role: "assistant", Content: tc.text}})
				if err != nil {
					t.Fatal(err)
				}
				return response(string(chunk) + "\n" + `{"done":true,"done_reason":"` + tc.reason + `"}` + "\n"), nil
			})
			var ordinary, tail strings.Builder
			result, err := client.ChatWithRepair(t.Context(), ollama.Request{}, func(update StreamUpdate) {
				if update.Reconciled {
					tails++
					tail.WriteString(update.Chunk.Message.Content)
					if update.Retry != 0 || len(update.Chunk.Drafts)+len(update.Chunk.Calls) != 0 {
						t.Fatal("reconciliation carried an action or retry")
					}
				} else {
					ordinary.WriteString(update.Chunk.Message.Content)
				}
			})
			if err != nil || calls != 1 || result.Message.Content != tc.text || result.Reason != tc.reason || ordinary.String() != tc.ordinary || tail.String() != tc.tail || tails > 1 || (tails == 1) != (tc.tail != "") {
				t.Fatalf("prose reconciliation changed: result=%+v ordinary=%q tail=%q tails=%d calls=%d err=%v", result, ordinary.String(), tail.String(), tails, calls, err)
			}
		})
	}
}

func TestRepairStopsAfterThreeRetriesAndRetainsInvalidAnswer(t *testing.T) {
	t.Parallel()
	client := New(config.Default())
	calls := 0
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		return response(missingStream()), nil
	})
	result, err := client.ChatWithRepair(t.Context(), ollama.Request{}, nil)
	if calls != 4 || err == nil || !strings.Contains(err.Error(), "3 retries") || !strings.Contains(result.Message.Content, "wraith::MISSING") || !result.Message.Interrupted {
		t.Fatalf("unexpected exhaustion: calls=%d result=%+v err=%v", calls, result, err)
	}
}

func TestRepairDoesNotRetryTransportFailuresOrOverflow(t *testing.T) {
	t.Parallel()

	for _, transportFailure := range []bool{true, false} {
		client := New(config.Default())
		calls := 0
		client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			calls++

			if transportFailure {
				return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("unauthorized"))}, nil
			}
			return response(missingStream()), nil
		})
		_, err := client.ChatWithRepair(t.Context(), ollama.Request{Options: ollama.Options{Context: 240, Predict: 64}}, nil)
		if err == nil || calls != 1 {
			t.Fatalf("unexpected retry: calls=%d err=%v", calls, err)
		}
	}
}

// TestARequestInTheOtherFenceIsTakenAsTheRequestItIs spends no second answer on a tool object written in the
// command fence, on a command object written in the tool fence, or on a request object that ends the answer
// in a json fence.
func TestARequestInTheOtherFenceIsTakenAsTheRequestItIs(t *testing.T) {
	client := extensionClient(t)
	calls, retries := 0, 0
	answer := "```wraith-run\n" + `{"tool":"extension","name":"inspect","arguments":{"path":"open"}}` + "\n```"
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		data, err := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: answer}})
		if err != nil {
			t.Fatal(err)
		}
		return response(string(data)), nil
	})
	ask := func() ollama.Response {
		result, err := client.ChatWithRepair(t.Context(), ollama.Request{ExecutionMode: "agent", Messages: []session.Message{{Role: "user", Content: "inspect it"}}}, func(update StreamUpdate) {
			if update.Retry > 0 {
				retries++
			}
		})
		if err != nil || retries != 0 || result.Message.Interrupted {
			t.Fatalf("the request cost a second answer: calls=%d retries=%d err=%v", calls, retries, err)
		}
		return result
	}
	if request, err := contextual.RequestedTool(ask().Message.Content); err != nil || request == nil || request.Name != "inspect" || calls != 1 {
		t.Fatalf("a tool object in the command fence: %+v, %v", request, err)
	}
	answer = "```wraith-tool\n" + `{"command":"printf ready","reason":"check"}` + "\n```"
	if request, err := contextual.RequestedCommand(ask().Message.Content); err != nil || request == nil || request.Command != "printf ready" || calls != 2 {
		t.Fatalf("a command object in the tool fence: %+v, %v", request, err)
	}
	answer = "I will check.\n```json\n" + `{"title":"Print it","command":"printf ready","reason":"check"}` + "\n```"
	if request, err := contextual.RequestedCommand(ask().Message.Content); err != nil || request == nil || request.Command != "printf ready" || calls != 3 {
		t.Fatalf("an answer that ends with the request object in a json fence: %+v, %v", request, err)
	}
}

func TestRepairCorrectsBarePrivateNamesInSuggestionsAndRequests(t *testing.T) {
	t.Parallel()

	for _, actionable := range []bool{false, true} {
		t.Run(fmt.Sprint(actionable), func(t *testing.T) {
			t.Parallel()
			client := New(config.Default())
			client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET_DOMAIN", Value: "private.example"}}, nil)
			calls := 0
			client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				calls++
				var req ollama.Request
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Fatal(err)
				}

				reference := "TARGET_DOMAIN"
				if calls > 1 {
					feedback := req.Messages[len(req.Messages)-1].Content
					if !strings.Contains(feedback, "bare private variable TARGET_DOMAIN") || strings.Contains(feedback, "private.example") {
						t.Fatal("repair omitted correction or leaked the value")
					}
					reference = "wraith::TARGET_DOMAIN"
				}

				command := "dig +short " + reference
				content := "```bash\n" + command + "\n```"
				if actionable {
					data, _ := json.Marshal(contextual.CommandRequest{Command: command, Reason: "inspect the configured target"})
					content = "```wraith-run\n" + string(data) + "\n```"
				}

				data, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}})
				return response(string(data)), nil
			})
			result, err := client.ChatWithRepair(t.Context(), ollama.Request{ExecutionMode: "agent", PrivateInventory: true}, nil)
			if err != nil || calls != 2 || !strings.Contains(result.Message.Content, "wraith::TARGET_DOMAIN") {
				t.Fatalf("bare name did not recover: calls=%d result=%q err=%v", calls, result.Message.Content, err)
			}

			request, err := contextual.RequestedCommand(result.Message.Content)
			if err != nil || (request != nil) != actionable {
				t.Fatal("repair changed a suggestion into an execution request")
			}

			expanded, _ := client.Variables.Expand(result.Message.Content)
			if !strings.Contains(expanded, "private.example") {
				t.Fatal("corrected reference did not resolve locally")
			}
		})
	}
}
