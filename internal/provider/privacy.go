package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// privateRequest copies and redacts outbound context while rejecting private routing and credential collisions.
func (c *Client) privateRequest(request ollama.Request) (*Client, ollama.Request, error) {
	copy := *c
	if c.Profile.Kind == "" {
		return nil, request, config.MissingProvider(c.Name)
	}

	for _, value := range []string{c.Base, c.Profile.BaseURL, request.Model, c.Profile.APIKey, os.Getenv(c.Profile.KeyEnv)} {
		if c.Variables.Contains(value) {
			return nil, request, errors.New("private variable collides with provider routing or credentials")
		}
	}

	if effort, ok := request.Think.(string); ok && c.Variables.Contains(effort) {
		return nil, request, errors.New("private variable collides with provider thinking metadata")
	}

	for name, value := range c.Profile.Headers {
		if c.Variables.Contains(name) || c.Variables.Contains(value) {
			return nil, request, errors.New("private variable collides with a provider header")
		}
	}

	for _, argument := range c.Profile.Command {
		if c.Variables.Contains(argument) {
			return nil, request, errors.New("private variable collides with provider command arguments")
		}
	}

	extra, err := plainOptions(c.Profile.Extra)
	if err != nil {
		return nil, request, err
	}
	copy.Profile.Extra = map[string]any{}
	for name, value := range extra {
		if slices.Contains([]string{"messages", "system", "model", "stream", "tools", "tool_choice", "parallel_tool_calls", "action_protocol"}, name) {
			return nil, request, errors.New("provider extra cannot replace the request contract")
		}
		if c.Variables.Contains(name) {
			return nil, request, errors.New("private variable collides with a provider option name")
		}

		sanitized, err := redactOption(value, c.Variables)
		if err != nil {
			return nil, request, fmt.Errorf("provider extra %q: %w", name, err)
		}
		copy.Profile.Extra[name] = sanitized
	}

	copy.Profile.Environment = []string{}
	privateNames := map[string]bool{}
	for _, entry := range c.Variables.Environment() {
		name, _, _ := strings.Cut(entry, "=")
		privateNames[name] = true
	}

	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		if privateNames[name] || c.Variables.Contains(value) {
			if name == c.Profile.KeyEnv || name == "OPENAI_API_KEY" || name == "ANTHROPIC_API_KEY" || name == "CLAUDE_CODE_OAUTH_TOKEN" {
				return nil, request, errors.New("private variable collides with provider authentication environment: " + name)
			}
			continue
		}

		copy.Profile.Environment = append(copy.Profile.Environment, entry)
	}

	request.Messages = append([]session.Message(nil), request.Messages...)
	policy := ""
	switch request.ExecutionMode {
	case "agent":
		policy = contextual.AgentPrompt
	case "blocks":
		policy = contextual.BlocksPrompt
	}
	if policy != "" && len(request.Messages) > 0 && request.Messages[0].Role == "system" {
		request.Messages[0].Content = strings.Replace(request.Messages[0].Content, "\n\n"+policy, "", 1)
	}
	native, err := c.nativeActions(request)
	if err != nil {
		return nil, request, err
	}
	request.Tools = nil
	replayed := native && (c.Profile.Kind == "ollama" || c.Profile.Kind == "openai" || c.Profile.Kind == "anthropic" || c.Profile.Kind == "chatgpt")
	if adapter, ok := c.Adapter.(Replayer); ok && native && c.Profile.Kind == "plugin" {
		replayed = adapter.Replays()
	}
	if native {
		request.Tools = contextual.ActionTools(request.ExecutionMode)
		policy = contextual.NativePolicy(request.ExecutionMode, replayed)
	}

	extensionPolicy, extensionTools, err := c.extensionPolicy(request, native)
	if err != nil {
		return nil, request, err
	}
	request.Tools = append(request.Tools, extensionTools...)
	if extensionPolicy != "" {
		policy += "\n\n" + extensionPolicy
	}

	compactPolicy := ""
	switch request.CompactionTask {
	case "extract":
		compactPolicy = contextual.CompactPrompt
	case "audit":
		compactPolicy = contextual.AuditPrompt
	}
	if compactPolicy != "" && len(request.Messages) > 0 && request.Messages[0].Role == "system" {
		request.Messages[0].Content = strings.TrimPrefix(request.Messages[0].Content, compactPolicy)
	}

	ids := session.EvidenceIDs(request.Messages)
	for id, known := range request.RunIDs {
		if known {
			ids[id] = true
		}
	}

	for i := range request.Messages {
		request.Messages[i].Checkpoint = nil
		if evidence := request.Messages[i].Evidence; evidence != nil {
			request.Messages[i].Content = session.Frame(evidence.Render(c.Variables.Redact))
			request.Messages[i].Evidence = nil
		} else {
			request.Messages[i] = contextual.RedactAnswer(request.Messages[i], c.Variables.Redact, ids)
			if request.Messages[i].Role == "assistant" {
				request.Messages[i].Content = contextual.ModernizeTools(request.Messages[i].Content)
			}
		}
		if !replayed {
			request.Messages[i].Content, request.Messages[i].Call = contextual.Put(request.Messages[i]), nil
		}
		request.Messages[i].Thinking, request.Messages[i].Thought, request.Messages[i].Shown = "", 0, ""
	}
	if replayed {
		request.Messages = contextual.NativeHistory(request.Messages, request.Tools)
	}

	correction := (&contextual.ActionProtocolError{Target: request.RepairAction}).Correction()
	if native && request.RepairAction != "" {
		correction = "Clarify execution intent. Request execution only through request_command with concrete command and reason strings. For examples, use ordinary shell blocks. Nothing from the rejected answer was executed."
	}
	if correction != "" && len(request.Messages) > 0 {
		request.Messages[len(request.Messages)-1].Content += "\n" + correction
	}

	if policy != "" {
		if len(request.Messages) > 0 && request.Messages[0].Role == "system" {
			request.Messages[0].Content += "\n\n" + policy
		} else {
			request.Messages = append([]session.Message{{Role: "system", Content: policy}}, request.Messages...)
		}
	}

	if compactPolicy != "" {
		if len(request.Messages) > 0 && request.Messages[0].Role == "system" {
			request.Messages[0].Content = compactPolicy + request.Messages[0].Content
		} else {
			request.Messages = append([]session.Message{{Role: "system", Content: compactPolicy}}, request.Messages...)
		}
	}

	if request.PrivateInventory {
		instructions, err := c.Variables.Instructions()
		if err != nil {
			return nil, request, err
		}
		if instructions != "" {
			if len(request.Messages) > 0 && request.Messages[0].Role == "system" {
				request.Messages[0].Content += instructions
			} else {
				request.Messages = append([]session.Message{{Role: "system", Content: instructions}}, request.Messages...)
			}
		}
	}

	return &copy, request, nil
}

// plainOptions gives extra options the types json reads back, so redaction knows every map and list that is sent.
// yaml reads a map with a key that is not text into a type of its own.
func plainOptions(options map[string]any) (map[string]any, error) {
	data, err := json.Marshal(options)
	if err != nil {
		return nil, fmt.Errorf("provider extra must contain json values: %w", err)
	}

	var plain map[string]any
	err = json.Unmarshal(data, &plain)
	return plain, err
}

// redactOption redacts strings in nested provider options and rejects private numbers and map keys.
func redactOption(value any, snapshot variables.Snapshot) (any, error) {
	switch v := value.(type) {
	case string:
		return snapshot.Redact(v), nil
	case float64:
		if name := snapshot.NumberName(v); name != "" {
			return nil, fmt.Errorf("private variable %s collides with a number; change or remove the number", name)
		}
		return v, nil
	case []any:
		out := make([]any, len(v))
		for i, entry := range v {
			sanitized, err := redactOption(entry, snapshot)
			if err != nil {
				return nil, err
			}
			out[i] = sanitized
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, entry := range v {
			if snapshot.Contains(key) {
				return nil, errors.New("private variable collides with a provider option name")
			}

			sanitized, err := redactOption(entry, snapshot)
			if err != nil {
				return nil, err
			}
			out[key] = sanitized
		}
		return out, nil
	default:
		return v, nil
	}
}
