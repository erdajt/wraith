package provider

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/variables"
)

type Client struct {
	Tools     *modeltool.Catalog
	Adapter   Adapter
	Transform func(context.Context, string, PromptData) (PromptData, error)
	Variables variables.Snapshot
	*ollama.Client
	Profile config.Provider
	Name    string
	// Data is where a profile's sign-in is kept; empty means the user's own data directory.
	Data string
}

// New creates a client for the selected provider profile.
func New(c config.Config) *Client {
	p := c.Providers[c.Provider]
	base := p.BaseURL
	if p.Kind == "ollama" && base == "" {
		base = c.Host
	}
	return &Client{Client: ollama.New(base), Profile: p, Name: c.Provider}
}

// api builds an api transport with the client's profile and http client.
func (c *Client) api() *API { return &API{Config: c.Profile, HTTP: c.HTTP, Name: c.Name, Data: c.Data} }

// Models discovers models through the selected provider after checking private metadata.
func (c *Client) Models(ctx context.Context) ([]ollama.Model, error) {
	private, _, err := c.privateRequest(ollama.Request{})
	if err != nil {
		return nil, err
	}
	c = private
	if c.Profile.Kind == "plugin" {
		if c.Adapter == nil {
			return nil, fmt.Errorf("plugin provider %s is unavailable", c.Name)
		}
		return c.Adapter.Models(ctx)
	}

	if c.Profile.Kind == "ollama" {
		models, err := c.Client.Models(ctx)
		c.describe(ctx, models)
		return models, err
	}

	if c.Profile.Kind == "codex-cli" && c.Profile.Listed() {
		catalog, err := codexCatalog(ctx, c.Profile)
		if err != nil {
			return nil, err
		}

		models := make([]ollama.Model, 0, len(catalog))
		for _, model := range catalog {
			entry := ollama.Model{Name: model.Name, Context: model.Context}
			entry.Thinking.Values, entry.Thinking.Default = thinkingLevels(model.Efforts), model.Default
			models = append(models, entry)
		}
		return models, nil
	}

	if strings.HasSuffix(c.Profile.Kind, "-cli") {
		if c.Profile.Kind == "claude-cli" && c.Profile.Listed() {
			if catalog, err := claudeCatalog(ctx, c.Profile); err == nil {
				return claudeEntries(catalog), nil
			}
		}
		var models []ollama.Model
		for _, name := range c.Profile.Catalog() {
			models = append(models, ollama.Model{Name: name, Thinking: ollama.Thinking{Values: thinkingLevels(c.Profile.Efforts())}})
		}
		return models, nil
	}

	return c.api().Models(ctx)
}

// Show loads model metadata or checks provider readiness and resolves thinking options.
func (c *Client) Show(ctx context.Context, model string) (ollama.Info, error) {
	private, _, privacyErr := c.privateRequest(ollama.Request{Model: model})
	if privacyErr != nil {
		return ollama.Info{}, privacyErr
	}
	c = private
	if c.Profile.Kind == "plugin" {
		if c.Adapter == nil {
			return ollama.Info{}, fmt.Errorf("plugin provider %s is unavailable", c.Name)
		}
		return c.Adapter.Show(ctx, model)
	}

	if c.Profile.Kind == "ollama" {
		return c.Client.Show(ctx, model)
	}

	info := ollama.Info{Capabilities: []string{"completion"}}
	info.Thinking.Values = thinkingLevels(c.Profile.Efforts())

	if strings.HasSuffix(c.Profile.Kind, "-cli") {
		if len(c.Profile.Command) == 0 {
			return info, fmt.Errorf("cli command is empty")
		}

		_, err := exec.LookPath(c.Profile.Command[0])
		if err == nil && c.Profile.Kind == "codex-cli" {
			catalog, _ := codexCatalog(ctx, c.Profile)
			info = codexInfo(catalog, model, info)
		}
		if err == nil && c.Profile.Kind == "claude-cli" && len(c.Profile.Thinking) == 0 {
			catalog, _ := claudeCatalog(ctx, c.Profile)
			for _, entry := range catalog {
				if entry.Name == model {
					info.Thinking.Values = thinkingLevels(entry.Efforts)
				}
			}
		}
		return info, err
	}

	models, err := c.Models(ctx)
	for _, entry := range models {
		if entry.Name != model {
			continue
		}
		if info.ContextWindow = entry.Context; len(info.Thinking.Values) == 0 {
			info.Thinking = entry.Thinking
		}
	}
	return info, err
}

// EnsureServer checks or starts the server for ollama profiles; other providers need no server.
func (c *Client) EnsureServer(ctx context.Context, auto bool, path string) error {
	if c.Profile.Kind == "ollama" {
		private, _, err := c.privateRequest(ollama.Request{})
		if err != nil {
			return err
		}
		return private.Client.EnsureServer(ctx, auto, path)
	}
	return nil
}

// Fit loads an ollama model with the largest context its graphics card holds and returns that context;
// other providers need no preload and keep the window their model reports.
func (c *Client) Fit(ctx context.Context, model, keepAlive string, info ollama.Info, options ollama.Options, remembered int) (int, error) {
	if c.Profile.Kind != "ollama" {
		return info.ContextWindow, nil
	}
	private, _, err := c.privateRequest(ollama.Request{Model: model})
	if err != nil {
		return 0, err
	}
	return private.Client.Fit(ctx, model, keepAlive, info, options, remembered)
}

// Load warms an ollama model; other providers need no preload.
func (c *Client) Load(ctx context.Context, model, keepAlive string, options ollama.Options) error {
	if c.Profile.Kind == "ollama" {
		private, _, err := c.privateRequest(ollama.Request{Model: model})
		if err != nil {
			return err
		}
		return private.Client.Load(ctx, model, keepAlive, options)
	}
	return nil
}

// Chat redacts the request, checks its budget and streams it through the selected provider.
// codex streams through its app server; one too old to have it answers through exec, whole messages at a time.
// several native calls are an agent's: the first is the answer's request, and the rest follow it one by one.
func (c *Client) Chat(ctx context.Context, request ollama.Request, emit func(ollama.Response)) (ollama.Response, error) {
	request, err := c.transformRequest(ctx, request)
	if err != nil {
		return ollama.Response{}, err
	}
	private, sanitized, err := c.privateRequest(request)
	if err != nil {
		return ollama.Response{}, err
	}
	c, request = private, sanitized

	input, err := requestTokens(request)
	if err != nil {
		return ollama.Response{}, err
	}
	if err := CheckContext(input, request.Options.Reserve(), request.Options.Context); err != nil {
		return ollama.Response{}, err
	}
	request.Options.Predict = replyRoom(request.Options, input)

	ctx, emit, settled := c.staged(ctx, request.Model, emit)
	defer settled()

	var result ollama.Response
	thoughts := thoughtSplit{emit: emit}
	switch c.Profile.Kind {
	case "plugin":
		if c.Adapter == nil {
			return ollama.Response{}, fmt.Errorf("plugin provider %s is unavailable", c.Name)
		}
		result, err = c.Adapter.Chat(ctx, request, thoughts.take)
		thoughts.settle(&result)
	case "ollama":
		result, err = c.Client.Chat(ctx, request, thoughts.take)
		thoughts.settle(&result)
	case "openai":
		result, err = c.api().OpenAI(ctx, request, thoughts.take)
		thoughts.settle(&result)
	case "anthropic":
		result, err = c.api().Anthropic(ctx, request, emit)
	case "chatgpt":
		result, err = c.api().Responses(ctx, request, emit)
	case "codex-cli":
		result, err := Codex(ctx, c.Profile, request, emit)
		if errors.Is(err, errNoAppServer) {
			return CLI(ctx, c.Profile, request, emit)
		}
		return result, err
	case "claude-cli":
		return CLI(ctx, c.Profile, request, emit)
	default:
		return ollama.Response{}, fmt.Errorf("unsupported provider kind: %s", c.Profile.Kind)
	}

	calls := result.Calls
	result.Calls = nil
	if cutShort(result, err) {
		return result, nil
	}
	if err != nil || len(calls) == 0 {
		return result, err
	}
	if !result.Done || len(request.Tools) == 0 {
		return result, &ollama.ActionError{Problem: "native action was incomplete or unavailable"}
	}
	if len(calls) > 1 && request.ExecutionMode != "agent" {
		return result, &ollama.ActionError{Problem: "request exactly one native action per response"}
	}
	content := result.Message.Content
	for i, call := range calls {
		said := ""
		if i == 0 {
			said = content
		}
		block, err := contextual.NormalizeAction(request.ExecutionMode, said, []ollama.Call{call}, c.extensionCatalog(request))
		if err != nil {
			return result, &ollama.ActionError{Problem: err.Error()}
		}
		if i == 0 {
			content = block
		} else {
			result.Further = append(result.Further, block)
		}
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	result.Message.Content = content
	return result, nil
}

// replyRoom is the most tokens a reply may take: the limit the request names, or with none what the context has
// left after the input, less a tenth of the input for what the estimate misses. a reply then ends where the
// context does, and the provider is not left to drop the start of the conversation to make room.
func replyRoom(options ollama.Options, input int) int {
	if options.Predict > 0 || options.Context <= 0 {
		return options.Predict
	}
	return max(options.Reserve(), options.Context-128-input-input/10)
}

// cutShort reports a reply the provider ended for length. a request it was cut in was never whole, so it is
// not an error to correct: the reply is returned as it stands, for the caller to continue or to leave.
func cutShort(result ollama.Response, err error) bool {
	var action *ollama.ActionError
	return result.Done && result.Reason == "length" && (err == nil || errors.As(err, &action))
}

// describe adds what each local model says of itself to its entry: the context it takes and whether it thinks.
// a model that cannot be asked keeps its bare entry.
func (c *Client) describe(ctx context.Context, models []ollama.Model) {
	var asked sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range models[:min(len(models), 64)] {
		asked.Add(1)
		go func(entry *ollama.Model) {
			defer asked.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			info, err := c.Client.Show(ctx, entry.Name)
			if err != nil {
				return
			}
			entry.Context, entry.Thinking = info.ContextLimit, info.Thinking
			if len(entry.Thinking.Values) == 0 && slices.Contains(info.Capabilities, "thinking") {
				entry.Thinking.Values = []any{true, false}
			}
		}(&models[i])
	}
	asked.Wait()
}
