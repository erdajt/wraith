package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/session"
)

type Options struct {
	Context     int     `json:"num_ctx"`
	Predict     int     `json:"num_predict"`
	Temperature float64 `json:"temperature"`
	Threads     int     `json:"num_thread,omitempty"`
}
type Request struct {
	Capabilities     []string          `json:"-"`
	Tools            []Tool            `json:"tools,omitempty"`
	RepairAction     string            `json:"-"`
	RunIDs           map[string]bool   `json:"-"`
	CompactionTask   string            `json:"-"`
	ExecutionMode    string            `json:"-"`
	PrivateInventory bool              `json:"-"`
	Directory        string            `json:"-"`
	Model            string            `json:"model"`
	Messages         []session.Message `json:"messages"`
	Think            any               `json:"think,omitempty"`
	Stream           bool              `json:"stream"`
	Format           any               `json:"format,omitempty"`
	KeepAlive        string            `json:"keep_alive"`
	Options          Options           `json:"options"`
}
type Response struct {
	Calls []Call `json:"-"`
	// Thinks marks a streamed piece that carries no text and says the model has begun to think.
	Thinks       bool            `json:"-"`
	Message      session.Message `json:"message"`
	Done         bool            `json:"done"`
	Reason       string          `json:"done_reason"`
	Error        string          `json:"error"`
	PromptCount  int             `json:"prompt_eval_count"`
	EvalCount    int             `json:"eval_count"`
	EvalDuration int64           `json:"eval_duration"`
}
type Info struct {
	ContextWindow int      `json:"context_window"`
	Capabilities  []string `json:"capabilities"`
	Thinking      struct {
		Values  []any `json:"values"`
		Default any   `json:"default"`
	} `json:"thinking"`
}

type Model struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Models lists models installed on the configured server.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/api/tags", nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.HTTP.Do(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama model list: http %d", resp.StatusCode)
	}

	var data struct {
		Models []Model `json:"models"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data); err != nil {
		return nil, err
	}
	return data.Models, nil
}

type Client struct {
	Base string
	HTTP *http.Client
}

// New creates a client whose requests use their supplied context for cancellation.
func New(base string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 0}}
}

// do posts json and reports server errors with a bounded response excerpt.
func (c *Client) do(ctx context.Context, path string, payload any) (*http.Response, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(r)
	if err != nil {
		return nil, fmt.Errorf("ollama: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()

		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, fmt.Errorf("ollama %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return resp, nil
}

// Show loads model metadata and derives its advertised context window.
func (c *Client) Show(ctx context.Context, model string) (Info, error) {
	var info Info
	resp, err := c.do(ctx, "/api/show", map[string]string{"model": model})
	if err != nil {
		return info, err
	}
	defer resp.Body.Close()

	var data struct {
		Info
		ModelInfo map[string]json.RawMessage `json:"model_info"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&data)
	info = data.Info

	for key, raw := range data.ModelInfo {
		if strings.HasSuffix(key, ".context_length") {
			var capacity int
			if json.Unmarshal(raw, &capacity) == nil && capacity > 0 {
				if info.ContextWindow == 0 || capacity < info.ContextWindow {
					info.ContextWindow = capacity
				}
			}
		}
	}

	return info, err
}

type wireMessage struct {
	Role     string     `json:"role"`
	Content  string     `json:"content"`
	Thinking string     `json:"thinking,omitempty"`
	Calls    []wireCall `json:"tool_calls,omitempty"`
	Tool     string     `json:"tool_name,omitempty"`
}

type wireCall struct {
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

// wire writes messages as the chat endpoint reads them, a call as a call and its result as a tool's.
func wire(messages []session.Message) []wireMessage {
	out := make([]wireMessage, len(messages))
	for i, m := range messages {
		out[i] = wireMessage{Role: m.Role, Content: m.Content, Thinking: m.Thinking}
		switch {
		case m.Call == nil:
		case m.Role == "tool":
			out[i].Tool = m.Call.Name
		default:
			out[i].Calls = make([]wireCall, 1)
			out[i].Calls[0].Function.Name, out[i].Calls[0].Function.Arguments = m.Call.Name, m.Call.Arguments
		}
	}
	return out
}

// Chat streams response chunks and returns the accumulated answer and usage.
func (c *Client) Chat(ctx context.Context, req Request, emit func(Response)) (Response, error) {
	req.Stream = true
	resp, err := c.do(ctx, "/api/chat", struct {
		Request
		Messages []wireMessage `json:"messages"`
	}{req, wire(req.Messages)})
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()

	s := bufio.NewScanner(resp.Body)
	s.Buffer(make([]byte, 64<<10), 4<<20)
	var result Response
	var content, thinking strings.Builder
	var calls []Call

	for s.Scan() {
		if len(bytes.TrimSpace(s.Bytes())) == 0 {
			continue
		}

		var wire struct {
			Response
			Message struct {
				session.Message
				Calls []struct {
					Function struct {
						Name      string          `json:"name"`
						Arguments json.RawMessage `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		}
		if err = json.Unmarshal(s.Bytes(), &wire); err != nil {
			return result, fmt.Errorf("invalid ollama stream: %w", err)
		}
		chunk := wire.Response
		chunk.Message = wire.Message.Message
		if chunk.Error != "" {
			return result, errors.New(chunk.Error)
		}
		for _, call := range wire.Message.Calls {
			if len(req.Tools) == 0 || len(calls) > 0 || len(call.Function.Name) > 128 || len(call.Function.Arguments) > 32768 {
				return result, &ActionError{Problem: "native request is unavailable, duplicated or exceeds its size limit"}
			}
			calls = append(calls, Call{Name: call.Function.Name, Arguments: call.Function.Arguments})
		}

		content.WriteString(chunk.Message.Content)
		thinking.WriteString(chunk.Message.Thinking)
		if content.Len()+thinking.Len() > 16<<20 {
			return result, errors.New("response exceeds 16 mib")
		}

		if emit != nil {
			emit(chunk)
		}

		if chunk.Done {
			result = chunk
			result.Message = session.Message{Role: "assistant", Content: content.String(), Thinking: thinking.String()}
			if len(calls) > 0 && chunk.Reason != "stop" {
				return result, &ActionError{Problem: "native request ended without successful completion"}
			}
			result.Calls = calls
			return result, nil
		}
	}

	result.Message = session.Message{Role: "assistant", Content: content.String(), Thinking: thinking.String()}
	if err = s.Err(); err != nil {
		return result, err
	}
	return result, errors.New("ollama stream ended without a completion marker")
}

// Think maps a thinking setting to an advertised value or reports an unsupported mode.
func (i Info) Think(mode string) (any, error) {
	if mode == "auto" {
		return nil, nil
	}

	var wanted any = mode
	if mode == "on" {
		wanted = true
	}
	if mode == "off" {
		wanted = false
	}

	for _, v := range i.Thinking.Values {
		if v == wanted {
			return wanted, nil
		}
	}

	if len(i.Thinking.Values) == 0 {
		for _, cap := range i.Capabilities {
			if cap == "thinking" && (mode == "on" || mode == "off") {
				return wanted, nil
			}
		}

		if mode == "off" {
			return false, nil
		}
	}

	return nil, fmt.Errorf("model does not advertise thinking=%s; use auto or a supported /think value", mode)
}

// Usage converts response counters and timing into session usage.
func (r Response) Usage(estimate int) session.Usage {
	u := session.Usage{Prompt: r.PromptCount, Output: r.EvalCount, InputEstimate: estimate}
	if r.EvalDuration > 0 {
		u.TokensPerSecond = float64(r.EvalCount) / time.Duration(r.EvalDuration).Seconds()
	}
	return u
}
