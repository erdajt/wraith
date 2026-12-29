package provider

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	sdkconfig "github.com/anthropics/anthropic-sdk-go/v2/config"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// anthropicClient builds the official client for a profile. a key the profile holds or names is used as it is;
// without one the client finds ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN, then the console sign-in of `ant auth login`,
// which it keeps fresh. the sdk names its routes from the api's root, so a base ending at its version loses that part.
// the sdk's idle limit for streams stays off: with it, the sdk no longer stops a request that has no credential.
func (a *API) anthropicClient() anthropic.Client {
	client := *a.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	opts := []option.RequestOption{option.WithHTTPClient(&client), option.WithStreamIdleTimeout(0)}
	if base := strings.TrimSuffix(strings.TrimRight(a.Config.BaseURL, "/"), "/v1"); base != "" {
		opts = append(opts, option.WithBaseURL(base))
	}
	key := a.Config.APIKey
	if a.Config.KeyEnv != "" {
		if value := os.Getenv(a.Config.KeyEnv); value != "" {
			key = value
		}
	}
	if key != "" {
		opts = append(opts, option.WithAPIKey(key))
	}
	for name, value := range a.Config.Headers {
		opts = append(opts, option.WithHeader(name, value))
	}
	return anthropic.NewClient(opts...)
}

// anthropicError says what a failed call means to the user without the request it carried.
func anthropicError(err error) error {
	var failed *anthropic.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &failed):
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal([]byte(failed.RawJSON()), &body)
		said := fmt.Sprintf("provider returned http %d; check credentials, model and request settings", failed.StatusCode)
		if message := strings.Join(strings.Fields(body.Error.Message), " "); message != "" {
			said += ": " + message[:min(len(message), 300)]
		}
		return errors.New(said)
	case strings.Contains(err.Error(), "no Anthropic credentials found"):
		if refused := refusedSignIn(); refused != nil {
			return refused
		}
		return errors.New("no anthropic credential: set " + "ANTHROPIC_API_KEY" + " or the profile's key, or sign in to the console with `ant auth login`")
	}
	return err
}

// refusedSignIn says why the sdk does not use the console sign-in saved on this machine, or nothing when none is saved.
// a notice is cut at the end of its line, so what repairs the sign-in comes first and where it is comes last.
func refusedSignIn() error {
	if profile, set := os.LookupEnv("ANTHROPIC_PROFILE"); set && profile == "" {
		return errors.New("ANTHROPIC_PROFILE is set but empty: unset it to use the anthropic sign-in of this machine")
	}
	_, err := sdkconfig.LoadConfig()
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}

	reason := cmp.Or(errors.Unwrap(err), err).Error()
	if problem, repair, found := strings.Cut(reason, "Fix: "); found {
		reason = repair + " · " + strings.TrimSpace(problem)
	}
	return fmt.Errorf("anthropic sign-in refused: %s (in %s)", reason, sdkconfig.DefaultDir())
}

// Anthropic streams a messages response through the official sdk and accumulates content, thinking and usage.
// the text of adaptive thinking is asked for: without it the newer models think and show nothing.
// calls come one block after another: the last one is open until its block stops.
func (a *API) Anthropic(ctx context.Context, req ollama.Request, emit func(ollama.Response)) (ollama.Response, error) {
	var system []string
	var messages []anthropic.MessageParam
	for _, m := range req.Messages {
		switch {
		case m.Role == "system":
			system = append(system, m.Content)
		case m.Call == nil && m.Role == "assistant":
			messages = append(messages, anthropic.NewAssistantMessage(anthropic.NewTextBlock(m.Content)))
		case m.Call == nil:
			messages = append(messages, anthropic.NewUserMessage(anthropic.NewTextBlock(m.Content)))
		case m.Role == "tool":
			messages = append(messages, anthropic.NewUserMessage(anthropic.NewToolResultBlock(m.Call.ID, m.Content, false)))
		default:
			var blocks []anthropic.ContentBlockParamUnion
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, anthropic.NewTextBlock(m.Content))
			}
			input := m.Call.Arguments
			if !json.Valid(input) || len(input) == 0 || input[0] != '{' {
				input = json.RawMessage("{}")
			}
			messages = append(messages, anthropic.NewAssistantMessage(append(blocks, anthropic.NewToolUseBlock(m.Call.ID, input, m.Call.Name))...))
		}
	}

	if req.Format != nil {
		system = append(system, "Return a single valid JSON object without markdown fences.")
	}

	params := anthropic.MessageNewParams{Model: anthropic.Model(req.Model), Messages: messages, MaxTokens: int64(a.replyCeiling(req.Model, req.Options.Predict))}
	if text := strings.Join(system, "\n\n"); text != "" {
		params.System = []anthropic.TextBlockParam{{Text: text}}
	}
	for _, tool := range req.Tools {
		var schema map[string]any
		_ = json.Unmarshal(tool.Function.Parameters, &schema)
		input := anthropic.ToolInputSchemaParam{Properties: schema["properties"], ExtraFields: map[string]any{}}
		for name, value := range schema {
			switch name {
			case "type", "properties":
			case "required":
				for _, field := range value.([]any) {
					if text, ok := field.(string); ok {
						input.Required = append(input.Required, text)
					}
				}
			default:
				input.ExtraFields[name] = value
			}
		}
		params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{Name: tool.Function.Name, Description: anthropic.String(tool.Function.Description), InputSchema: input}})
	}
	if req.Think == false {
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfDisabled: &anthropic.ThinkingConfigDisabledParam{}}
	} else if req.Think != nil {
		effort, named := req.Think.(string)
		if a.Config.ThinkingMode == "adaptive" || a.Config.ThinkingMode == "" && named {
			params.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{Display: anthropic.ThinkingConfigAdaptiveDisplaySummarized}}
			if named {
				params.OutputConfig = anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(effort)}
			}
		} else {
			if req.Options.Predict <= 1024 {
				return ollama.Response{}, errors.New("anthropic thinking requires a reply_limit greater than 1024")
			}
			params.Thinking = anthropic.ThinkingConfigParamOfEnabled(int64(max(1024, req.Options.Predict/2)))
		}
	}

	var extra []option.RequestOption
	for key, value := range a.Config.Extra {
		extra = append(extra, option.WithJSONSet(key, value))
	}

	start := time.Now()
	client := a.anthropicClient()
	stream := client.Messages.NewStreaming(ctx, params, extra...)
	defer stream.Close()
	result := ollama.Response{Message: session.Message{Role: "assistant"}}

	var calls []session.Call
	callIndex := -1
	callClosed := true
	take := func(event anthropic.MessageStreamEventUnion) error {
		if result.Done {
			return errors.New("anthropic stream continued after completion")
		}

		if result.Reason != "" && (event.Type == "message_start" || strings.HasPrefix(event.Type, "content_block_") || event.Delta.StopReason != "") {
			return &ollama.ActionError{Problem: "anthropic message continued after its stop reason"}
		}

		text, thinking := "", ""
		var drafts []ollama.CallDelta
		switch event.Type {
		case "message_start":
			result.PromptCount = int(event.Message.Usage.InputTokens)
		case "content_block_start":
			if event.ContentBlock.Type == "tool_use" {
				if len(req.Tools) == 0 || !callClosed || len(calls) >= ollama.MaxCalls || int(event.Index) <= callIndex || event.ContentBlock.ID == "" || len(event.ContentBlock.ID) > 256 || len(event.ContentBlock.Name) > 128 || result.Reason != "" {
					return &ollama.ActionError{Problem: "native request is unavailable, one too many or out of order"}
				}
				if strings.TrimSpace(event.ContentBlock.JSON.Input.Raw()) != "{}" {
					return &ollama.ActionError{Problem: "native request must stream arguments after its empty input object"}
				}
				callIndex, callClosed, calls = int(event.Index), false, append(calls, session.Call{Name: event.ContentBlock.Name})
				drafts = append(drafts, ollama.CallDelta{Index: len(calls) - 1, Name: event.ContentBlock.Name})
			}
			text, thinking = event.ContentBlock.Text, event.ContentBlock.Thinking
			if kind := event.ContentBlock.Type; (kind == "thinking" || kind == "redacted_thinking") && thinking == "" && emit != nil {
				emit(ollama.Response{Thinks: true})
			}
		case "content_block_delta":
			if event.Delta.Type == "input_json_delta" {
				if callIndex < 0 || int(event.Index) != callIndex || callClosed || result.Reason != "" {
					return &ollama.ActionError{Problem: "native arguments arrived outside their tool block"}
				}
				call := &calls[len(calls)-1]
				call.Arguments = append(call.Arguments, event.Delta.PartialJSON...)
				if len(call.Arguments) > modeltool.MaxArguments {
					return &ollama.ActionError{Problem: fmt.Sprintf("native arguments exceed %d kib", modeltool.MaxArguments>>10)}
				}
				if event.Delta.PartialJSON != "" {
					drafts = append(drafts, ollama.CallDelta{Index: len(calls) - 1, Arguments: event.Delta.PartialJSON})
				}
			}
			text, thinking = event.Delta.Text, event.Delta.Thinking
		case "content_block_stop":
			if callIndex >= 0 && int(event.Index) == callIndex {
				if callClosed {
					return &ollama.ActionError{Problem: "native tool block closed more than once"}
				}
				callClosed = true
			}
		case "message_delta":
			if event.Delta.StopReason != "" {
				result.Reason = string(event.Delta.StopReason)
			}
			if event.Usage.OutputTokens > 0 {
				result.EvalCount = int(event.Usage.OutputTokens)
			}
		case "message_stop":
			result.Done = true
		}

		result.Message.Content += text
		result.Message.Thinking += thinking
		if len(result.Message.Content)+len(result.Message.Thinking) > 16<<20 {
			return errors.New("provider response exceeds 16 mib")
		}

		if emit != nil && (text != "" || thinking != "" || len(drafts) > 0) {
			emit(ollama.Response{Drafts: drafts, Message: session.Message{Role: "assistant", Content: text, Thinking: thinking}})
		}
		return nil
	}
	var err error
	for err == nil && stream.Next() {
		err = take(stream.Current())
	}
	if err == nil {
		err = anthropicError(stream.Err())
	}
	result.EvalDuration = time.Since(start).Nanoseconds()
	if result.Reason == "max_tokens" {
		result.Reason = "length"
	}
	if err == nil && !result.Done {
		err = errors.New("anthropic stream ended before completion")
	}
	if err == nil && len(calls) > 0 {
		if result.Reason != "tool_use" || !callClosed {
			err = &ollama.ActionError{Problem: "native request ended without a successful tool completion"}
		} else {
			result.Calls = calls
		}
	}
	return result, err
}

var replyCeilings sync.Map

const unlistedReplyCeiling = 64000

// replyCeiling is the max_tokens a request is sent with. the api takes none above the model's own ceiling and
// none that names no count, so the room a reply was given is held to what the list said of the model, and to
// 64000 for a model no list named.
func (a *API) replyCeiling(model string, room int) int {
	ceiling := unlistedReplyCeiling
	if listed, ok := replyCeilings.Load(a.Config.BaseURL + "\x00" + model); ok {
		ceiling = listed.(int)
	}
	if room <= 0 {
		return ceiling
	}
	return min(room, ceiling)
}

// anthropicModels lists every model the credential can use, each with its capacity and the effort levels it takes.
func (a *API) anthropicModels(ctx context.Context) ([]ollama.Model, error) {
	client := a.anthropicClient()
	var models []ollama.Model
	pages := client.Models.ListAutoPaging(ctx, anthropic.ModelListParams{Limit: anthropic.Int(1000)})
	for pages.Next() {
		listed := pages.Current()
		if listed.ID == "" {
			continue
		}
		entry := ollama.Model{Name: listed.ID, Label: listed.DisplayName, Context: int(listed.MaxInputTokens)}
		if listed.MaxTokens > 0 {
			replyCeilings.Store(a.Config.BaseURL+"\x00"+listed.ID, int(listed.MaxTokens))
		}
		entry.Thinking.Values = thinkingLevels(a.Config.Thinking)
		if effort := listed.Capabilities.Effort; len(a.Config.Thinking) == 0 {
			for _, level := range []struct {
				name string
				has  bool
			}{{"low", effort.Low.Supported}, {"medium", effort.Medium.Supported}, {"high", effort.High.Supported}, {"xhigh", effort.Xhigh.Supported}, {"max", effort.Max.Supported}} {
				if level.has {
					entry.Thinking.Values = append(entry.Thinking.Values, level.name)
				}
			}
		}
		models = append(models, entry)
	}
	if err := anthropicError(pages.Err()); err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, errors.New("provider returned no models; configure providers.<name>.models or select a model id directly")
	}
	return models, nil
}
