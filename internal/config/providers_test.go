package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProviderConfigurationRejectsMalformedEndpointsAndOverrides(t *testing.T) {
	for _, edit := range []func(*Config){
		func(c *Config) { c.Provider = "missing" },
		func(c *Config) { c.Providers["bad"] = Provider{Kind: "openai", BaseURL: "https://user:secret@host/v1"} },
		func(c *Config) { c.Providers["bad"] = Provider{Kind: "claude-cli"} },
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
	text := "provider: claude\nthinking: xhigh\nproviders:\n  claude:\n    kind: claude-cli\n    command: [claude]\n    model: configured-model\n    thinking: [low, high, xhigh]\n"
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

// TestARetiredCodexProfileGivesWayToChatgpt loads what older builds saved, so nobody's workspace stops starting.
func TestARetiredCodexProfileGivesWayToChatgpt(t *testing.T) {
	profile := "providers:\n  mine:\n    kind: codex-cli\n    command: [codex]\n    model: "
	for _, test := range []struct{ name, file, provider, model, retired string }{
		{"the default model is dropped", "provider: mine\nmodel: default\nthinking: ultra\n" + profile + "default\n", "chatgpt", "default", "chatgpt replaces it"},
		{"a real model is kept", "provider: mine\nmodel: gpt-5.5\n" + profile + "gpt-5.5\n", "chatgpt", "gpt-5.5", "chatgpt replaces it"},
		{"a model only the profile names is kept", "provider: mine\n" + profile + "gpt-5.5\n", "chatgpt", "gpt-5.5", "chatgpt replaces it"},
		{"the built-in profile was never written", "provider: codex\nmodel: default\n", "chatgpt", "default", "chatgpt replaces it"},
		{"another provider is in use", "provider: claude\nmodel: opus\n" + profile + "default\n", "claude", "opus", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(test.file), 0600); err != nil {
				t.Fatal(err)
			}

			c, err := Load(path)
			if err != nil || c.Provider != test.provider || c.Model != test.model {
				t.Fatalf("loaded %s with model %q: %v", c.Provider, c.Model, err)
			}
			if !strings.Contains(c.Retired, test.retired) || (c.Retired == "") != (test.retired == "") {
				t.Fatalf("the user is told %q", c.Retired)
			}
			if _, kept := c.Providers["mine"]; kept {
				t.Fatal("the retired profile is still offered")
			}
		})
	}
}

// TestEveryProviderSaysWhatItIs keeps a service that only speaks another's protocol from reading as that other.
func TestEveryProviderSaysWhatItIs(t *testing.T) {
	c := Default()
	c.Providers["mine"] = Provider{Kind: "openai", BaseURL: "http://127.0.0.1:8000/v1"}
	c.Providers["gateway"] = Provider{Kind: "anthropic", BaseURL: "https://gateway.example/v1"}
	c.Providers["gpu"] = Provider{Kind: "ollama", BaseURL: "http://gpu.example:11434"}
	for name, want := range map[string]string{
		"ollama": "local models", "openai": "OpenAI API", "anthropic": "Anthropic API", "chatgpt": "ChatGPT plan", "deepseek": "DeepSeek API", "claude": "Claude subscription",
		"mine": "OpenAI-compatible API at 127.0.0.1:8000", "gateway": "Anthropic-compatible API at gateway.example", "gpu": "ollama at gpu.example:11434",
	} {
		if label := c.ProviderLabel(name); !strings.HasPrefix(label, want) {
			t.Errorf("%s is listed as %q", name, label)
		}
	}

	c.Host = "http://gpu.example:11434"
	if label := c.ProviderLabel("ollama"); label != "ollama at gpu.example:11434" {
		t.Errorf("a remote host is listed as %q", label)
	}
}
