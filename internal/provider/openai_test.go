package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

type transport func(*http.Request) (*http.Response, error)

// RoundTrip answers with the test's reply. anthropic names each event of a stream on a line before its data,
// and its sdk reads events by that name, so a reply to its messages route is given the names its data carries.
func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	reply, err := t(r)
	if err == nil && reply != nil && strings.HasSuffix(r.URL.Path, "/v1/models") && reply.Header.Get("Content-Type") == "" {
		reply.Header.Set("Content-Type", "application/json")
	}
	if err != nil || reply == nil || !strings.HasSuffix(r.URL.Path, "/v1/messages") {
		return reply, err
	}
	body, _ := io.ReadAll(reply.Body)
	var named strings.Builder
	for _, block := range strings.SplitAfter(string(body), "\n\n") {
		var event struct {
			Type string `json:"type"`
		}
		if data, found := strings.CutPrefix(strings.TrimSpace(block), "data: "); found && json.Unmarshal([]byte(data), &event) == nil && event.Type != "" {
			named.WriteString("event: " + event.Type + "\n")
		}
		named.WriteString(block)
	}
	reply.Body, reply.Request = io.NopCloser(strings.NewReader(named.String())), r
	return reply, nil
}

// TestMain gives the tests a key of their own, so none of them reads a credential of this machine.
func TestMain(m *testing.M) {
	os.Setenv("ANTHROPIC_API_KEY", "test-key")
	os.Unsetenv("ANTHROPIC_AUTH_TOKEN")
	os.Unsetenv("ANTHROPIC_PROFILE")
	os.Exit(m.Run())
}
func response(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

func TestCompatibleStreamPreservesReasoningUsageAndRequest(t *testing.T) {
	a := API{Config: config.Provider{BaseURL: "https://provider.invalid/v1", APIKey: "private", TokenField: "max_completion_tokens"}, HTTP: &http.Client{}}
	a.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer private" {
			t.Error("request routing or authentication missing")
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}

		if body["max_completion_tokens"] != float64(1234) || body["num_ctx"] != nil {
			t.Error("wrong generation options")
		}

		return response("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"check\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3}}\n\ndata: [DONE]\n\n"), nil
	})
	var streamed string
	result, err := a.OpenAI(context.Background(), ollama.Request{Model: "model", Messages: []session.Message{{Role: "user", Content: "question"}}, Options: ollama.Options{Predict: 1234}}, func(r ollama.Response) { streamed += r.Message.Content })
	if err != nil || !result.Done || result.Message.Content != "answer" || result.Message.Thinking != "check" || streamed != "answer" || result.PromptCount != 10 {
		t.Fatalf("result: %+v %v", result, err)
	}
}

func TestCompatibleStreamRejectsTruncationAndDoesNotExposeErrorBodies(t *testing.T) {
	a := API{Config: config.Provider{BaseURL: "https://provider.invalid"}, HTTP: &http.Client{}}
	a.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		return response("data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"), nil
	})
	result, err := a.OpenAI(context.Background(), ollama.Request{}, nil)
	if err == nil || result.Message.Content != "partial" {
		t.Fatal("truncated response accepted or lost")
	}

	a.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		r := response("secret echoed token")
		r.StatusCode = 401
		return r, nil
	})
	_, err = a.Models(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("provider error leaked response body")
	}
}

func TestCompatibleThinkingUsesStringEffort(t *testing.T) {
	for _, test := range []struct {
		input any
		want  string
	}{{false, "none"}, {true, "medium"}, {"xhigh", "xhigh"}} {
		a := API{Config: config.Provider{BaseURL: "https://provider.invalid", ThinkingMode: "reasoning_effort"}, HTTP: &http.Client{}}
		a.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}

			if body["reasoning_effort"] != test.want {
				t.Fatalf("effort: %v", body["reasoning_effort"])
			}

			return response("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
		})

		if _, err := a.OpenAI(context.Background(), ollama.Request{Think: test.input}, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCompatibleEndMarkerRequiresFinishedChoice(t *testing.T) {
	a := API{Config: config.Provider{BaseURL: "https://provider.invalid"}, HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		return response("data: [DONE]\n\n"), nil
	})}}

	if _, err := a.OpenAI(context.Background(), ollama.Request{}, nil); err == nil {
		t.Fatal("empty incomplete stream accepted")
	}
}

func TestThinkingModeKeepsSelectedEffort(t *testing.T) {
	a := API{Config: config.Provider{BaseURL: "https://provider.invalid", ThinkingMode: "thinking"}, HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		mode, _ := body["thinking"].(map[string]any)
		if mode["type"] != "enabled" || body["reasoning_effort"] != "high" {
			t.Fatal("thinking dropped selected effort")
		}

		return response("data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
	})}}

	if _, err := a.OpenAI(context.Background(), ollama.Request{Think: "high"}, nil); err != nil {
		t.Fatal(err)
	}
}
