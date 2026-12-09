package provider

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/erdajt/wraith/internal/ollama"
)

// thoughtClock times the thinking blocks of a claude stream: the stream says where one opens and closes, and
// often nothing else about it.
type thoughtClock struct {
	emit  func(ollama.Response)
	since time.Time
	block int
}

// observe notes a thinking block that opens or closes, and adds the time it took to the reply.
func (c *thoughtClock) observe(data []byte, result *ollama.Response) {
	var event struct {
		Type  string `json:"type"`
		Event struct {
			Type  string `json:"type"`
			Index int    `json:"index"`
			Block struct {
				Type string `json:"type"`
			} `json:"content_block"`
		} `json:"event"`
	}
	if json.Unmarshal(data, &event) != nil || event.Type != "stream_event" {
		return
	}
	switch {
	case event.Event.Type == "content_block_start" && (event.Event.Block.Type == "thinking" || event.Event.Block.Type == "redacted_thinking"):
		c.since, c.block = time.Now(), event.Event.Index
		if c.emit != nil {
			c.emit(ollama.Response{Thinks: true})
		}
	case event.Event.Type == "content_block_stop" && !c.since.IsZero() && event.Event.Index == c.block:
		result.Message.Thought += max(1, time.Since(c.since).Milliseconds())
		c.since = time.Time{}
	}
}

// cliEvent accumulates cli response events and rejects native tool execution events.
func cliEvent(kind string, data []byte, result *ollama.Response, emit func(ollama.Response)) error {
	var event struct {
		Type   string `json:"type"`
		Error  bool   `json:"is_error"`
		Result string `json:"result"`
		Item   struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"item"`
		Event struct {
			Block struct {
				Type string `json:"type"`
			} `json:"content_block"`
			Delta struct {
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"delta"`
		} `json:"event"`
		Usage struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		} `json:"usage"`
		Models map[string]struct {
			Window int `json:"contextWindow"`
		} `json:"modelUsage"`
	}
	if err := json.Unmarshal(data, &event); err != nil {
		return err
	}

	chunk := ollama.Response{}
	if kind == "codex-cli" {
		switch event.Item.Type {
		case "command_execution", "file_change", "mcp_tool_call", "web_search":
			return errors.New("cli attempted native tools; use wraith command requests instead")
		}

		switch event.Type {
		case "error", "turn.failed":
			return errors.New("codex reported a failed turn; check cli authentication and configuration")
		case "item.completed":
			switch event.Item.Type {
			case "agent_message":
				chunk.Message.Content = event.Item.Text
			case "reasoning":
				chunk.Message.Thinking = event.Item.Text
			}
		case "turn.completed":
			result.Done = true
			result.Reason = "stop"
			result.PromptCount = event.Usage.Input
			result.EvalCount = event.Usage.Output
		}
	} else {
		switch event.Type {
		case "stream_event":
			if event.Event.Block.Type == "tool_use" || event.Event.Block.Type == "server_tool_use" {
				return errors.New("cli attempted native tools; use wraith command requests instead")
			}
			chunk.Message.Content = event.Event.Delta.Text
			chunk.Message.Thinking = event.Event.Delta.Thinking
		case "result":
			if event.Error {
				return errors.New("claude reported a failed turn; check cli authentication and configuration")
			}
			if result.Message.Content == "" {
				chunk.Message.Content = event.Result
			}
			result.Done = true
			result.Reason = "stop"
			result.PromptCount = event.Usage.Input
			result.EvalCount = event.Usage.Output
			for _, used := range event.Models {
				result.Window = max(result.Window, used.Window)
			}
		}
	}

	result.Message.Content += chunk.Message.Content
	result.Message.Thinking += chunk.Message.Thinking
	if len(result.Message.Content)+len(result.Message.Thinking) > 16<<20 {
		return errors.New("cli response exceeds 16 mib")
	}

	if emit != nil && (chunk.Message.Content != "" || chunk.Message.Thinking != "") {
		emit(chunk)
	}
	return nil
}
