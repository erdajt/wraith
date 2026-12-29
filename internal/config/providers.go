package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
)

type Provider struct {
	Environment    []string          `json:"-" yaml:"-"`
	Context        int               `json:"context" yaml:"context"`
	ModelContexts  map[string]int    `json:"model_contexts" yaml:"model_contexts"`
	Kind           string            `json:"kind" yaml:"kind"`
	ActionProtocol string            `json:"action_protocol" yaml:"action_protocol"`
	BaseURL        string            `json:"base_url" yaml:"base_url"`
	APIKey         string            `json:"api_key" yaml:"api_key"`
	KeyEnv         string            `json:"key_env" yaml:"key_env"`
	Headers        map[string]string `json:"headers" yaml:"headers"`
	Model          string            `json:"model" yaml:"model"`
	Models         []string          `json:"models" yaml:"models"`
	Command        []string          `json:"command" yaml:"command"`
	SystemPrompt   string            `json:"system_prompt" yaml:"system_prompt"`
	Thinking       []string          `json:"thinking" yaml:"thinking"`
	ThinkingMode   string            `json:"thinking_mode" yaml:"thinking_mode"`
	TokenField     string            `json:"token_field" yaml:"token_field"`
	Extra          map[string]any    `json:"extra" yaml:"extra"`
}

// Listed reports whether a profile leaves its models to the provider: it names none, or only the default
// an older build saved.
func (p Provider) Listed() bool {
	return len(p.Models) == 0 || len(p.Models) == 1 && p.Models[0] == "default"
}

// Catalog returns the models a claude profile offers when the cli itself cannot be asked: the ones it names, or
// the aliases the cli resolves itself.
func (p Provider) Catalog() []string {
	if !p.Listed() {
		return p.Models
	}
	return []string{"default", "fable", "opus", "sonnet", "haiku"}
}

// Efforts returns the thinking levels a profile offers, defaulting to the levels the claude cli accepts.
func (p Provider) Efforts() []string {
	if p.Kind == "claude-cli" && len(p.Thinking) == 0 {
		return []string{"low", "medium", "high", "xhigh", "max"}
	}
	return p.Thinking
}

// ProviderLabel says what a profile is and what it is used with. services that speak another's protocol share its
// kind, so they are told apart by their address.
func (c Config) ProviderLabel(name string) string {
	p := c.Providers[name]
	base := p.BaseURL
	if base == "" && p.Kind == "ollama" {
		base = c.Host
	}
	host, server := "", ""
	if address, err := url.Parse(base); err == nil {
		host, server = address.Host, address.Hostname()
	}

	switch p.Kind {
	case "claude-cli":
		return "Claude subscription · the installed claude program"
	case "chatgpt":
		return "ChatGPT plan · sign-in"
	case "plugin":
		return "added by an extension"
	case "ollama":
		if ip := net.ParseIP(server); server == "localhost" || ip.IsLoopback() {
			return "local models through ollama"
		}
		return "ollama at " + host
	case "anthropic":
		if server == "api.anthropic.com" {
			return "Anthropic API · key or Console sign-in"
		}
		return "Anthropic-compatible API at " + host
	}
	switch server {
	case "api.openai.com":
		return "OpenAI API · key"
	case "api.deepseek.com":
		return "DeepSeek API · key · OpenAI-compatible"
	}
	return "OpenAI-compatible API at " + host
}

// DefaultProviders returns the built-in local, api and cli provider profiles.
func DefaultProviders() map[string]Provider {
	return map[string]Provider{
		"ollama":    {Kind: "ollama"},
		"openai":    {Kind: "openai", BaseURL: "https://api.openai.com/v1", KeyEnv: "OPENAI_API_KEY", TokenField: "max_completion_tokens"},
		"anthropic": {Kind: "anthropic", BaseURL: "https://api.anthropic.com/v1", KeyEnv: "ANTHROPIC_API_KEY"},
		"chatgpt":   {Kind: "chatgpt", BaseURL: "https://api.openai.com/v1"},
		"deepseek":  {Kind: "openai", BaseURL: "https://api.deepseek.com", KeyEnv: "DEEPSEEK_API_KEY", TokenField: "max_tokens"},
		"claude":    {Kind: "claude-cli", Command: []string{"claude"}, Models: []string{"default"}, Model: "default"},
	}
}

// retireCodex removes the profiles that ran the codex program, which this build no longer does, whatever their
// name. where one was in use the chatgpt profile takes over with its model, except for a default only codex could
// resolve, and Retired tells the user.
func (c *Config) retireCodex() {
	used, active := c.Providers[c.Provider]
	for name, p := range c.Providers {
		if p.Kind == "codex-cli" {
			delete(c.Providers, name)
		}
	}
	if active && used.Kind != "codex-cli" || !active && c.Provider != "codex" {
		return
	}

	p, ok := c.Providers["chatgpt"]
	if !ok {
		p = DefaultProviders()["chatgpt"]
	}
	if c.Model == DefaultModel && used.Model != "" {
		c.Model = used.Model
	}
	if c.Model != DefaultModel && c.Model != "default" {
		p.Model = c.Model
	}
	if c.Providers == nil {
		c.Providers = map[string]Provider{}
	}
	c.Providers["chatgpt"] = p
	c.Provider, c.Model, c.Thinking = "chatgpt", p.Model, "auto"

	c.Retired = "codex is gone, chatgpt replaces it"
	if c.Model == "" {
		c.Model = "default"
	}
}

// MissingProvider says that a conversation's provider is not in the configuration and how to choose another.
func MissingProvider(name string) error {
	return fmt.Errorf("provider %s is not configured · /provider chooses another", name)
}

// ValidateProviders checks provider profiles, model catalogs and transport settings.
func (c Config) ValidateProviders() error {
	if _, ok := c.Providers[c.Provider]; !ok {
		return fmt.Errorf("unknown provider: %s", c.Provider)
	}

	for name, p := range c.Providers {
		if p.Context < 0 {
			return fmt.Errorf("provider %s context must be zero for automatic or a positive integer", name)
		}
		for model, capacity := range p.ModelContexts {
			if strings.TrimSpace(model) == "" || capacity < 1 {
				return fmt.Errorf("provider %s model contexts need a model id and positive capacity", name)
			}
		}

		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("provider names cannot be empty")
		}
		if !slices.Contains([]string{"ollama", "openai", "anthropic", "chatgpt", "claude-cli", "plugin"}, p.Kind) {
			return fmt.Errorf("provider %s has an unsupported kind", name)
		}

		if p.Kind == "claude-cli" {
			if len(p.Command) == 0 || strings.TrimSpace(p.Command[0]) == "" {
				return fmt.Errorf("provider %s needs a command", name)
			}
		} else if p.Kind != "plugin" && (p.BaseURL != "" || p.Kind != "ollama") {
			u, err := url.Parse(p.BaseURL)
			if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return fmt.Errorf("provider %s needs an http base_url without credentials or query parameters", name)
			}
		}

		if !slices.Contains([]string{"", "reasoning_effort", "thinking", "adaptive"}, p.ThinkingMode) {
			return fmt.Errorf("provider %s has an unsupported thinking_mode", name)
		}
		if !slices.Contains([]string{"", "max_tokens", "max_completion_tokens"}, p.TokenField) {
			return fmt.Errorf("provider %s has an unsupported token_field", name)
		}
		if !slices.Contains([]string{"", "auto", "native", "text"}, p.ActionProtocol) || p.ActionProtocol == "native" && p.Kind == "claude-cli" {
			return fmt.Errorf("provider %s has an unsupported action_protocol", name)
		}

		if _, err := json.Marshal(p.Extra); err != nil {
			return fmt.Errorf("provider %s extra must contain json values: %w", name, err)
		}
		for key := range p.Extra {
			if slices.Contains([]string{"messages", "system", "model", "stream", "tools", "tool_choice", "parallel_tool_calls", "action_protocol"}, key) {
				return fmt.Errorf("provider %s extra cannot replace %s", name, key)
			}
		}
	}

	return nil
}
