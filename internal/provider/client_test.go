package provider

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
)

func TestRemoteStartupDoesNotLoadAnOllamaModel(t *testing.T) {
	c := config.Default()
	c.Provider = "openai"
	client := New(c)
	calls := 0
	client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++

		if r.URL.Path != "/v1/models" || r.Method != "GET" {
			t.Error("remote startup tried local loading")
		}

		return response(`{"data":[{"id":"remote-model"}]}`), nil
	})

	if err := client.EnsureServer(context.Background(), true, "ignored"); err != nil {
		t.Fatal(err)
	}

	if _, err := client.Show(context.Background(), "remote-model"); err != nil {
		t.Fatal(err)
	}

	if err := client.Load(context.Background(), "remote-model", "2m", ollama.Options{}); err != nil {
		t.Fatal(err)
	}

	if calls != 1 {
		t.Fatalf("startup calls %d", calls)
	}
}

func TestClaudePickerListsAliasesAndEffortsWhenTheCliCannotBeAsked(t *testing.T) {
	c := config.Default()
	c.Provider = "claude"
	profile := c.Providers["claude"]
	profile.Command = []string{"sh"}
	c.Providers["claude"] = profile
	client := New(c)
	client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		t.Error("claude catalog used the network")
		return response(`{}`), nil
	})

	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, model := range models {
		names = append(names, model.Name)
	}
	if !slices.Equal(names, []string{"default", "fable", "opus", "sonnet", "haiku"}) {
		t.Fatalf("models: %v", names)
	}

	info, err := client.Show(context.Background(), "opus")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(info.Thinking.Values, []any{"low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("efforts: %v", info.Thinking.Values)
	}
}

// TestClaudePickerListsWhatTheCliOffers reads the models and each one's effort levels from the cli's own answer.
func TestClaudePickerListsWhatTheCliOffers(t *testing.T) {
	script := filepath.Join(t.TempDir(), "claude")
	answer := `{"type":"control_response","response":{"subtype":"success","request_id":"wraith-models","response":{"models":[` +
		`{"value":"default","displayName":"Default","supportedEffortLevels":["low","high"]},{"value":"claude-haiku-4-5","displayName":"Haiku 4.5"}]}}}`
	if err := os.WriteFile(script, []byte("#!/bin/sh\nread request\necho '{\"type\":\"system\"}'\necho '"+answer+"'\nsleep 5\n"), 0700); err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Provider = "claude"
	profile := c.Providers["claude"]
	profile.Command = []string{script}
	c.Providers["claude"] = profile
	client := New(c)

	models, err := client.Models(context.Background())
	if err != nil || len(models) != 2 || models[0].Name != "default" || models[1].Label != "Haiku 4.5" || !slices.Equal(models[0].Thinking.Values, []any{"low", "high"}) {
		t.Fatalf("models: %+v, %v", models, err)
	}
	for model, want := range map[string][]any{"default": {"low", "high"}, "claude-haiku-4-5": nil} {
		if info, err := client.Show(context.Background(), model); err != nil || !slices.Equal(info.Thinking.Values, want) {
			t.Fatalf("%s takes %v: %v", model, info.Thinking.Values, err)
		}
	}
}

// TestApiListsCarryEachModelsCapacityAndLevels keeps what a model list says of a model, under the names services use.
func TestApiListsCarryEachModelsCapacityAndLevels(t *testing.T) {
	for kind, body := range map[string]string{
		"anthropic": `{"data":[{"id":"claude-opus-5-5","display_name":"Claude Opus 5.5","max_input_tokens":1000000,"capabilities":{"effort":{"supported":true,"low":{"supported":true},"high":{"supported":true},"max":{"supported":false}}}}]}`,
		"openai":    `{"data":[{"id":"served","context_length":65536}]}`,
	} {
		a := API{Config: config.Provider{Kind: kind, BaseURL: "https://api.invalid/v1"}, HTTP: &http.Client{}}
		a.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) { return response(body), nil })
		models, err := a.Models(context.Background())
		if err != nil || len(models) != 1 {
			t.Fatalf("%s: %+v, %v", kind, models, err)
		}
		want, levels := 65536, []any(nil)
		if kind == "anthropic" {
			want, levels = 1000000, []any{"low", "high"}
		}
		if models[0].Context != want || !slices.Equal(models[0].Thinking.Values, levels) {
			t.Fatalf("%s: %+v", kind, models[0])
		}
	}
}
