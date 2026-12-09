package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestProviderConfigurationRejectsMalformedEndpointsAndOverrides(t *testing.T) {
	for _, edit := range []func(*Config){
		func(c *Config) { c.Provider = "missing" },
		func(c *Config) { c.Providers["bad"] = Provider{Kind: "openai", BaseURL: "https://user:secret@host/v1"} },
		func(c *Config) { c.Providers["bad"] = Provider{Kind: "codex-cli"} },
		func(c *Config) {
			c.Providers["bad"] = Provider{Kind: "openai", BaseURL: "https://host/v1", Extra: map[string]any{"messages": "replace"}}
		},
	} {
		c := Default()
		edit(&c)

		if c.Validate() == nil {
			t.Fatal("invalid provider accepted")
		}
	}

	if err := Default().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestProviderThinkingValuesAndDefaultModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	text := "provider: codex\nthinking: xhigh\nproviders:\n  codex:\n    kind: codex-cli\n    command: [codex]\n    model: configured-model\n    thinking: [low, high, xhigh]\n"
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}

	c, err := Load(path)
	if err != nil || c.Model != "configured-model" || c.Thinking != "xhigh" {
		t.Fatalf("profile: %s %s %v", c.Model, c.Thinking, err)
	}

	c.Thinking = "unadvertised"

	if c.Validate() == nil {
		t.Fatal("unknown effort accepted")
	}

	if err := os.WriteFile(path, []byte(text+"model: explicit-model\n"), 0600); err != nil {
		t.Fatal(err)
	}

	c, err = Load(path)
	if err != nil || c.Model != "explicit-model" {
		t.Fatal("explicit model overridden")
	}
}

func TestClaudeProfileOffersCliAliasesAndEfforts(t *testing.T) {
	saved := Provider{Kind: "claude-cli", Command: []string{"claude"}, Models: []string{"default"}, Model: "default"}
	if got := saved.Catalog(); !slices.Equal(got, []string{"default", "fable", "opus", "sonnet", "haiku"}) {
		t.Fatalf("saved one-entry catalog: %v", got)
	}
	if got := saved.Efforts(); !slices.Equal(got, []string{"low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("default efforts: %v", got)
	}

	explicit := Provider{Kind: "claude-cli", Models: []string{"claude-custom", "default"}, Thinking: []string{"low"}}
	if !slices.Equal(explicit.Catalog(), explicit.Models) || !slices.Equal(explicit.Efforts(), explicit.Thinking) {
		t.Fatalf("explicit profile replaced: %v %v", explicit.Catalog(), explicit.Efforts())
	}

	other := Provider{Kind: "codex-cli", Models: []string{"default"}}
	if !slices.Equal(other.Catalog(), []string{"default"}) || other.Efforts() != nil {
		t.Fatalf("other cli profile changed: %v %v", other.Catalog(), other.Efforts())
	}

	c := Default()
	c.Provider = "claude"
	for _, effort := range []string{"xhigh", "max"} {
		c.Thinking = effort
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: %v", effort, err)
		}
	}

	c.Thinking = "unadvertised"
	if c.Validate() == nil {
		t.Fatal("unknown claude effort accepted")
	}

	c.Thinking = "xhigh"
	c.Providers["claude"] = explicit
	if c.Validate() == nil {
		t.Fatal("explicit thinking list did not replace the defaults")
	}
}
