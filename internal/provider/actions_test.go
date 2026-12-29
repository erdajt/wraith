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
)

func TestActionTransportSelectionAndPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind, mode   string
		capabilities []string
		native       bool
	}{
		{"ollama", "agent", []string{"tools"}, true},
		{"ollama", "agent", nil, false},
		{"plugin", "agent", []string{"tools"}, true},
		{"plugin", "agent", nil, false},
		{"openai", "agent", nil, true},
		{"anthropic", "blocks", nil, true},
		{"claude-cli", "agent", []string{"tools"}, false},
	} {
		t.Run(tc.kind+"/"+tc.mode, func(t *testing.T) {
			t.Parallel()
			c := config.Default()
			p := c.Providers[c.Provider]
			p.Kind = tc.kind
			c.Providers[c.Provider], c.Execution.Mode = p, tc.mode
			client := New(c)
			_, prepared, err := client.privateRequest(ollama.Request{Capabilities: tc.capabilities, ExecutionMode: tc.mode, Messages: contextual.ForChat(session.New("test"), c, "")})
			if err != nil {
				t.Fatal(err)
			}
			if (len(prepared.Tools) > 0) != tc.native {
				t.Fatal("wrong tool transport")
			}
			policy := prepared.Messages[0].Content
			if tc.native && (strings.Contains(policy, "fenced wraith-run") || strings.Contains(policy, "fenced wraith-tool")) {
				t.Fatal("native policy retained text protocol instructions")
			}
			if tc.native && tc.mode == "blocks" && len(prepared.Tools) != 1 {
				t.Fatal("blocks mode offered output tools")
			}
		})
	}
}

func TestCompactionAndStructuredRequestsExcludeTools(t *testing.T) {
	t.Parallel()
	client := New(config.Default())
	for _, request := range []ollama.Request{{ExecutionMode: "agent", CompactionTask: "extract"}, {ExecutionMode: "agent", Format: "json"}, {}} {
		request.Capabilities = []string{"tools"}
		_, prepared, err := client.privateRequest(request)
		if err != nil || len(prepared.Tools) != 0 {
			t.Fatalf("tools leaked into a non-chat request: %v", err)
		}
	}
}

func TestRequestBudgetIncludesToolsAndCannotOverflow(t *testing.T) {
	t.Parallel()
	request := ollama.Request{Options: ollama.Options{Context: 300, Predict: 64}}
	if !requestFits(request) {
		t.Fatal("empty request should fit")
	}
	request.Tools = contextual.ActionTools("agent")
	if requestFits(request) {
		t.Fatal("schemas were not budgeted")
	}
	request.Options.Context = int(^uint(0) >> 1)
	request.Options.Predict = request.Options.Context
	if requestFits(request) {
		t.Fatal("output reservation overflowed")
	}
}

// TestAServerThatRefusesToolsIsAskedWithoutThem repeats a request a server turned down for its tools as text, takes
// the call out of the answer, and offers that model no tools again.
func TestAServerThatRefusesToolsIsAskedWithoutThem(t *testing.T) {
	t.Parallel()
	c := config.Default()
	c.Provider = "openai"
	p := c.Providers[c.Provider]
	p.BaseURL = "http://no-tools.invalid/v1"
	c.Providers[c.Provider] = p
	client := New(c)
	t.Cleanup(func() { withoutTools.Delete(client.toolless("small")) })
	var offered []bool
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		offered = append(offered, body["tools"] != nil)
		if body["tools"] != nil {
			refused := response(`{"error":{"message":"this model does not support tools"}}`)
			refused.StatusCode = http.StatusBadRequest
			return refused, nil
		}
		chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": "looking\n\n```wraith-run\n{\"command\":\"ls\",\"reason\":\"look\"}\n```"}, "finish_reason": "stop"}}})
		return response("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"), nil
	})
	request := ollama.Request{Model: "small", ExecutionMode: "agent", Options: ollama.Options{Predict: 256, Context: 100000}, Messages: []session.Message{{Role: "user", Content: "look"}}}
	for range 2 {
		var streamed strings.Builder
		result, err := client.ChatWithRepair(t.Context(), request, func(update StreamUpdate) { streamed.WriteString(update.Chunk.Message.Content) })
		if err != nil || (result.Note != "") != (len(offered) == 2) || len(result.Calls) != 1 || result.Calls[0].Name != "request_command" || result.Message.Content != "looking" || strings.Contains(streamed.String(), "wraith-run") {
			t.Fatalf("the call written as text was not taken: %+v, %q, %v", result, streamed.String(), err)
		}
	}
	if !slices.Equal(offered, []bool{true, false, false}) {
		t.Fatalf("tools were offered as %v", offered)
	}
}

// TestAServerThatRefusesEverythingKeepsItsTools does not take a failure that has nothing to do with tools, but
// repeats the request, for a refusal of them.
func TestAServerThatRefusesEverythingKeepsItsTools(t *testing.T) {
	t.Parallel()
	c := config.Default()
	c.Provider = "openai"
	p := c.Providers[c.Provider]
	p.BaseURL = "http://broken.invalid/v1"
	c.Providers[c.Provider] = p
	client := New(c)
	asked := 0
	client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		asked++
		refused := response(`{"error":"unsupported temperature in {tools: []}"}`)
		refused.StatusCode = http.StatusBadRequest
		return refused, nil
	})
	request := ollama.Request{Model: "small", ExecutionMode: "agent", Options: ollama.Options{Predict: 256, Context: 100000}, Messages: []session.Message{{Role: "user", Content: "look"}}}
	if _, err := client.ChatWithRepair(t.Context(), request, nil); err == nil || !strings.Contains(err.Error(), "http 400") || asked != 2 || !client.nativeActions(request) {
		t.Fatalf("after %d requests tools are offered: %t, %v", asked, client.nativeActions(request), err)
	}
}

// TestWhichRefusalsAreAboutTools tells the ways servers turn tools down from failures that only speak of them.
func TestWhichRefusalsAreAboutTools(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status int
		said   string
		tools  bool
	}{
		{400, "registry.ollama.ai/library/small does not support tools", true},
		{400, "function calling is not enabled for this model", true},
		{400, "functions are not supported at this time.", true},
		{400, "tools are not available for this model", true},
		{400, "function call is missing a thought_signature", true},
		{500, "tools param requires --jinja flag", true},
		{404, "no endpoints found that support tool use", true},
		{400, "the reasoning_content in the thinking mode must be passed back to the api", true},
		{400, "context length exceeded: 9000 tokens", false},
		{401, "tool use requires a key", false},
		{404, "unknown model", false},
		{429, "tool requests are not supported on this plan", false},
		{503, "unknown upstream failure in tool worker", false},
	} {
		if got := (&refusal{tc.status, tc.said}).ofTools(); got != tc.tools {
			t.Errorf("%d %q read as a refusal of tools: %t", tc.status, tc.said, got)
		}
	}
}

// TestAServerThatWantsItsThinkingBackIsAskedWithoutTools goes on with a model that takes tools only together with
// the thinking of its earlier answers.
func TestAServerThatWantsItsThinkingBackIsAskedWithoutTools(t *testing.T) {
	t.Parallel()
	c := config.Default()
	c.Provider = "deepseek"
	p := c.Providers[c.Provider]
	p.BaseURL = "http://thinks.invalid"
	c.Providers[c.Provider] = p
	client := New(c)
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Tools    []any
			Messages []map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		for _, m := range body.Messages {
			if m["role"] == "assistant" && len(body.Tools) > 0 && m["reasoning_content"] == nil {
				refused := response(`{"error":{"message":"The reasoning_content in the thinking mode must be passed back to the API."}}`)
				refused.StatusCode = http.StatusBadRequest
				return refused, nil
			}
		}
		return response(`data: {"choices":[{"index":0,"delta":{"content":"ready"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"), nil
	})
	request := ollama.Request{Model: "deep", ExecutionMode: "agent", Options: ollama.Options{Predict: 256, Context: 100000}, Messages: []session.Message{{Role: "user", Content: "look"}}}
	for range 2 {
		result, err := client.ChatWithRepair(t.Context(), request, nil)
		if err != nil || result.Message.Content != "ready" {
			t.Fatalf("a turn of %d messages: %q, %v", len(request.Messages), result.Message.Content, err)
		}
		request.Messages = append(request.Messages, session.Message{Role: "assistant", Content: "ready", Thinking: "kept here"}, session.Message{Role: "user", Content: "go on"})
	}
}
