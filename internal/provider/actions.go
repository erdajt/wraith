package provider

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
)

// withoutTools remembers the models of openai-compatible servers that turned down a request for offering tools.
var withoutTools sync.Map

// toolless names a model of this server in withoutTools.
func (c *Client) toolless(model string) string { return c.Profile.BaseURL + "\x00" + model }

// nativeActions reports whether the model makes its calls as function calls, or writes them into its text.
func (c *Client) nativeActions(request ollama.Request) bool {
	if request.CompactionTask != "" || request.Format != nil || request.ExecutionMode == "" {
		return false
	}
	switch c.Profile.Kind {
	case "anthropic", "chatgpt":
		return true
	case "openai":
		_, refused := withoutTools.Load(c.toolless(request.Model))
		return !refused
	case "ollama", "plugin":
		return slices.Contains(request.Capabilities, "tools")
	}
	return false
}

// ContextError reports an input and output reservation that exceed the available context.
type ContextError struct{ Input, Output, Capacity int }

// Error describes the context reservation and the available recovery options.
func (e *ContextError) Error() string {
	return fmt.Sprintf("context budget: about %d input + %d output tokens exceeds %d; compact, trim the prompt, or increase context", e.Input, e.Output, e.Capacity)
}

// CheckContext validates input and output reservations without overflowing integer arithmetic.
func CheckContext(input, output, capacity int) error {
	if capacity > 0 && (capacity < 128 || input > capacity-128 || output < 0 || output > capacity-128-input) {
		return &ContextError{Input: input, Output: output, Capacity: capacity}
	}
	return nil
}

// Estimate previews privacy-filtered usage without running request transformations.
func (c *Client) Estimate(request ollama.Request) (int, error) {
	_, prepared, err := c.privateRequest(request)
	if err != nil {
		return 0, err
	}
	if err := c.chosen(request.Model); err != nil {
		return 0, err
	}
	return requestTokens(prepared)
}

// requestTokens accounts for the policy and schemas present in a prepared request.
func requestTokens(request ollama.Request) (int, error) {
	input := contextual.Estimate(request.Messages)
	if len(request.Tools) > 0 {
		data, err := json.Marshal(request.Tools)
		if err != nil {
			return 0, err
		}
		input += (len(data)+2)/3 + 32
	}
	return input, nil
}

// requestFits checks the prepared transport's input and output reservation.
func requestFits(request ollama.Request) bool {
	input, err := requestTokens(request)
	return err == nil && CheckContext(input, request.Options.Reserve(), request.Options.Context) == nil
}
