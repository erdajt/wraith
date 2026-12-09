package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestAnthropicSeparatesSystemAndStreamsThinking(t *testing.T) {
	a := API{Config: config.Provider{Kind: "anthropic", BaseURL: "https://api.invalid/v1", APIKey: "private"}, HTTP: &http.Client{}}
	a.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/messages" || !strings.Contains(r.Header.Get("Authorization")+r.Header.Get("X-Api-Key"), "private") || r.Header.Get("anthropic-version") == "" {
			t.Errorf("the request went to %s without the key or the version", r.URL.Path)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}

		if system, _ := json.Marshal(body["system"]); !strings.Contains(string(system), `"text":"instructions"`) || len(body["messages"].([]any)) != 1 {
			t.Error("system prompt was not separated")
		}
		if thinking, _ := body["thinking"].(map[string]any); thinking["type"] != "adaptive" || thinking["display"] != "summarized" || body["output_config"].(map[string]any)["effort"] != "high" {
			t.Errorf("a named effort did not ask for adaptive thinking with its text: %v", body["thinking"])
		}

		return response("data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":42}}}\n\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"thinking\":\"reasoning\"}}\n\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"answer\"}}\n\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"},\"usage\":{\"output_tokens\":11}}\n\ndata: {\"type\":\"message_stop\"}\n\n"), nil
	})
	result, err := a.Anthropic(context.Background(), ollama.Request{Model: "model", Messages: []session.Message{{Role: "system", Content: "instructions"}, {Role: "user", Content: "question"}}, Think: "high", Options: ollama.Options{Predict: 2048}}, nil)
	if err != nil || !result.Done || result.Reason != "length" || result.Message.Thinking != "reasoning" || result.Message.Content != "answer" || result.PromptCount != 42 {
		t.Fatalf("result %+v %v", result, err)
	}
}

// TestAnthropicFindsItsCredentialWhereTheProfileHoldsNone takes the key of the environment when the profile names
// none, and says how to sign in when there is no credential at all.
func TestAnthropicFindsItsCredentialWhereTheProfileHoldsNone(t *testing.T) {
	t.Setenv("ANTHROPIC_CONFIG_DIR", t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "from-the-environment")
	a := API{Config: config.Provider{Kind: "anthropic", BaseURL: "https://api.invalid/v1"}, HTTP: &http.Client{}}
	sent := 0
	a.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if sent++; !strings.Contains(r.Header.Get("Authorization")+r.Header.Get("X-Api-Key"), "from-the-environment") {
			t.Error("the key of the environment did not reach the request")
		}
		return response("data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"answer\"}}\n\ndata: {\"type\":\"message_stop\"}\n\n"), nil
	})
	request := ollama.Request{Model: "model", Messages: []session.Message{{Role: "user", Content: "question"}}, Options: ollama.Options{Predict: 256}}
	if result, err := a.Anthropic(context.Background(), request, nil); err != nil || result.Message.Content != "answer" || sent != 1 {
		t.Fatalf("result %+v %v after %d requests", result, err, sent)
	}

	t.Setenv("ANTHROPIC_API_KEY", "")
	if _, err := a.Anthropic(context.Background(), request, nil); err == nil || !strings.Contains(err.Error(), "ant auth login") || sent != 1 {
		t.Fatalf("a request without a credential ended with %v after %d requests", err, sent)
	}
}
