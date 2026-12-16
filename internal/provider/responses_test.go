package provider

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/chatgpt"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// signedIn gives the chatgpt profile a sign-in with time left in a data directory of the test's own.
func signedIn(t *testing.T, native bool) *Client {
	t.Helper()
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	record, _ := json.Marshal(chatgpt.Record{ClientID: "oaiapp_1", Subject: "user-1", AccessToken: "plan-token", RefreshToken: "renew", ExpiresIn: 3600, Scopes: []string{"chatgpt.tokens.use.direct"}, SavedAt: time.Now()})
	directory := filepath.Join(data, "wraith", "chatgpt")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "account-chatgpt.json"), record, 0o600); err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Provider = "chatgpt"
	if native {
		profile := c.Providers[c.Provider]
		profile.ActionProtocol = "native"
		c.Providers[c.Provider] = profile
	}
	return New(c)
}

// TestAChatGPTPlanReplyIsAskedForTheWayItsRouteTakesIt checks the request openai documents for plan use and
// reads a reply with a reasoning summary, text and a call of one of wraith's tools.
func TestAChatGPTPlanReplyIsAskedForTheWayItsRouteTakesIt(t *testing.T) {
	client := signedIn(t, true)
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]json.RawMessage
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		if r.URL.String() != "https://api.openai.com/v1/responses" || r.Header.Get("Authorization") != "Bearer plan-token" {
			t.Errorf("the request went to %s without the sign-in's token", r.URL)
		}
		if string(body["store"]) != "false" || string(body["stream"]) != "true" || len(body["instructions"]) == 0 {
			t.Errorf("store, stream or instructions: %s", raw)
		}
		for _, refused := range []string{`"max_output_tokens"`, `"temperature"`, `"previous_response_id"`, `"role":"system"`} {
			if strings.Contains(string(raw), refused) {
				t.Errorf("the request carries %s, which this route refuses", refused)
			}
		}
		var tools []struct {
			Type, Name string
			Tools      []struct{ Type, Name string }
		}
		if json.Unmarshal(body["tools"], &tools) != nil || len(tools) != 1 || tools[0].Type != "namespace" || tools[0].Name != "wraith" || len(tools[0].Tools) == 0 || tools[0].Tools[0].Type != "function" {
			t.Errorf("tools are not in one namespace: %s", body["tools"])
		}
		if !strings.Contains(string(body["reasoning"]), `"effort":"high"`) || !strings.Contains(string(body["reasoning"]), `"summary":"auto"`) {
			t.Errorf("reasoning: %s", body["reasoning"])
		}
		var stream strings.Builder
		for _, event := range []string{
			`{"type":"response.reasoning_summary_text.delta","delta":"weighing it"}`,
			`{"type":"response.output_text.delta","delta":"checking"}`,
			`{"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"request_command","arguments":""}}`,
			`{"type":"response.function_call_arguments.delta","output_index":2,"item_id":"fc_1","delta":"{\"command\":\"printf "}`,
			`{"type":"response.function_call_arguments.done","output_index":2,"item_id":"fc_1","arguments":"{\"command\":\"printf ready\",\"reason\":\"check\"}"}`,
			`{"type":"response.output_item.done","output_index":2,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","namespace":"wraith","name":"request_command","arguments":"{\"command\":\"printf ready\",\"reason\":\"check\"}"}}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":11,"output_tokens":7}}}`,
		} {
			stream.WriteString("data: " + event + "\n\n")
		}
		return response(stream.String()), nil
	})
	request := ollama.Request{Model: "gpt-test", ExecutionMode: "agent", Think: "high", Options: ollama.Options{Predict: 2048, Context: 100000}, Messages: []session.Message{{Role: "system", Content: "be brief"}, {Role: "user", Content: "is it up"}}}
	var drafts [][]ollama.CallDelta
	result, err := client.Chat(t.Context(), request, func(chunk ollama.Response) {
		if len(chunk.Calls) > 0 {
			t.Fatal("unvalidated call was emitted")
		}
		if len(chunk.Drafts) > 0 {
			drafts = append(drafts, chunk.Drafts)
		}
	})
	if !reflect.DeepEqual(drafts, [][]ollama.CallDelta{
		{{Index: 0, Name: "request_command"}},
		{{Index: 0, Arguments: `{"command":"printf `}},
		{{Index: 0, Arguments: `ready","reason":"check"}`}},
	}) || len(result.Drafts) > 0 {
		t.Fatalf("draft snapshots duplicated or changed streamed arguments: %+v", drafts)
	}
	command, decoded := contextual.RequestedCommand(result.Message.Content)
	if err != nil || decoded != nil || command.Command != "printf ready" || result.Message.Thinking != "weighing it" || result.PromptCount != 11 || result.EvalCount != 7 {
		t.Fatalf("reply: %+v %v %v", result, err, decoded)
	}
}

// TestAChatGPTPlanListsItsModelsAndNamesARefusal reads the account's list and a refusal openai documents.
func TestAChatGPTPlanListsItsModelsAndNamesARefusal(t *testing.T) {
	client := signedIn(t, false)
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer plan-token" {
			t.Error("the sign-in's token is missing")
		}
		if r.Method == http.MethodGet {
			return response(`{"models":[{"slug":"gpt-b","display_name":"B","visibility":"list","context_window":400000,"default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"}]},{"slug":"gpt-hidden","visibility":"hide"},{"slug":"gpt-a","display_name":"A","visibility":"list"}]}`), nil
		}
		reply := response(`{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"limit","type":"usage"}}`)
		reply.StatusCode, reply.Request = http.StatusTooManyRequests, r
		reply.Header.Set("Content-Type", "application/json")
		reply.Header.Set("x-request-id", "req_1")
		return reply, nil
	})
	models, err := client.Models(t.Context())
	if err != nil || len(models) != 2 || models[0].Name != "gpt-b" || models[0].Label != "B" || models[0].Context != 400000 || len(models[0].Thinking.Values) != 2 || models[0].Thinking.Default != "medium" || models[1].Name != "gpt-a" {
		t.Fatalf("models: %+v %v", models, err)
	}
	_, err = client.Chat(t.Context(), ollama.Request{Model: "gpt-b", Options: ollama.Options{Predict: 64, Context: 100000}, Messages: []session.Message{{Role: "user", Content: "hello"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "http 429") || !strings.Contains(err.Error(), "subscription_sharing_usage_limit_exceeded") || !strings.Contains(err.Error(), chatgpt.Usage) || !strings.Contains(err.Error(), "req_1") {
		t.Fatalf("a refusal was not named: %v", err)
	}

	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if _, err := client.Models(t.Context()); !errors.Is(err, chatgpt.ErrSignedOut) {
		t.Fatalf("a profile that is not signed in: %v", err)
	}
}
