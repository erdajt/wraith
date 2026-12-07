package provider

import (
	"context"
	"net/http"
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

func TestClaudePickerListsAliasesAndEffortsWithoutDiscovery(t *testing.T) {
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
	if !slices.Equal(names, []string{"default", "fable", "opus", "sonnet"}) {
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
