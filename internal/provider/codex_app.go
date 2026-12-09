package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// errNoAppServer says the configured codex did not answer as an app server, so the turn was never started.
var errNoAppServer = errors.New("codex app server is unavailable")

// codexStartup bounds how long codex may take to answer as an app server before the older exec path is used.
var codexStartup = 10 * time.Second

// codexItems are the items a turn may produce. every other item is codex using a tool of its own, which wraith
// does not allow: the assistant acts only through the requests wraith shows the user.
var codexItems = []string{"userMessage", "agentMessage", "reasoning", "plan", "contextCompaction"}

// Codex runs one turn through the installed codex's app server. the instructions are wraith's own and replace
// codex's, the conversation is given as the messages it is made of, and the reply and the reasoning arrive
// piece by piece as the model writes them.
func Codex(ctx context.Context, cfg config.Provider, req ollama.Request, emit func(ollama.Response)) (ollama.Response, error) {
	result := ollama.Response{Message: session.Message{Role: "assistant"}}
	if len(cfg.Command) == 0 {
		return result, errors.New("cli command is empty")
	}

	environment := cfg.Environment
	if environment == nil {
		environment = os.Environ()
	}
	if cfg.APIKey != "" && cfg.KeyEnv != "" {
		environment = append(environment, cfg.KeyEnv+"="+cfg.APIKey)
	}
	if !codexServes(ctx, cfg.Command, environment) {
		return result, errNoAppServer
	}

	dir, err := os.MkdirTemp("", "wraith-provider-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(dir)

	var system []string
	var messages []session.Message
	for _, m := range req.Messages {
		if m.Role == "system" {
			system = append(system, m.Content)
		} else {
			messages = append(messages, session.Message{Role: m.Role, Content: m.Content})
		}
	}
	if req.Format != nil {
		system = append(system, "Return one valid JSON object without markdown fences.")
	}
	// the turn is opened by the last thing said to the assistant; everything before it is the thread's history.
	last := session.Message{Role: "user", Content: "Continue."}
	if n := len(messages); n > 0 && messages[n-1].Role != "assistant" {
		last, messages = messages[n-1], messages[:n-1]
	}
	history := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		role, kind := "user", "input_text"
		if m.Role == "assistant" {
			role, kind = "assistant", "output_text"
		}
		history = append(history, map[string]any{"type": "message", "role": role, "content": []map[string]string{{"type": kind, "text": m.Content}}})
	}

	argv := append(append([]string(nil), cfg.Command[1:]...), "app-server", "--disable", "shell_tool", "-c", "web_search=\"disabled\"", "-c", "apps._default.enabled=false")
	if req.Options.Context > 0 {
		argv = append(argv, "-c", "model_context_window="+strconv.Itoa(req.Options.Context))
	}
	argv = append(argv, "--listen", "stdio://")

	child, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(child, cfg.Command[0], argv...)
	cmd.Dir = dir
	cmd.Env = environment
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return result, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return result, err
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return result, fmt.Errorf("start provider cli: %w", err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()

	turn := codexTurn{result: &result, emit: emit, streamed: map[string]bool{}}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	encoder := json.NewEncoder(stdin)
	// call sends a request and reads until its answer, taking in what the server says meanwhile.
	call := func(id int, method string, params any, answer any) error {
		if err := encoder.Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			return err
		}
		for scanner.Scan() {
			var message codexMessage
			if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
				continue
			}
			if err := json.Unmarshal(scanner.Bytes(), &message); err != nil || message.ID == nil && message.Method == "" {
				return errNoAppServer
			}
			if message.Method != "" {
				if err := turn.take(message); err != nil {
					return err
				}
				continue
			}
			if string(*message.ID) != strconv.Itoa(id) {
				continue
			}
			if message.Error != nil {
				return fmt.Errorf("codex %s failed: %s", method, brief(message.Error.Message))
			}
			if answer == nil {
				return nil
			}
			return json.Unmarshal(message.Result, answer)
		}
		if err := scanner.Err(); err != nil {
			return err
		}
		return io.ErrUnexpectedEOF
	}
	fail := func(err error) (ollama.Response, error) {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, err
	}

	// a codex that does not speak the protocol is found out here, before anything was asked of the model.
	startup := time.AfterFunc(codexStartup, cancel)
	err = call(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "wraith", "version": "1"}}, nil)
	if !startup.Stop() || err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, errNoAppServer
	}
	if err := encoder.Encode(map[string]string{"method": "initialized"}); err != nil {
		return fail(err)
	}

	thread := map[string]any{"ephemeral": true, "cwd": dir, "sandbox": "read-only", "approvalPolicy": "never", "baseInstructions": strings.Join(system, "\n\n")}
	if req.Model != "" && req.Model != "default" {
		thread["model"] = req.Model
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := call(2, "thread/start", thread, &started); err != nil {
		return fail(err)
	}
	if len(history) > 0 {
		if err := call(3, "thread/inject_items", map[string]any{"threadId": started.Thread.ID, "items": history}, nil); err != nil {
			return fail(err)
		}
	}
	input := map[string]any{"threadId": started.Thread.ID, "input": []map[string]string{{"type": "text", "text": last.Content}}, "summary": "detailed"}
	if effort, ok := req.Think.(string); ok {
		input["effort"] = effort
	}
	if err := call(4, "turn/start", input, nil); err != nil {
		return fail(err)
	}
	for !result.Done && scanner.Scan() {
		var message codexMessage
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			return fail(fmt.Errorf("invalid codex message: %w", err))
		}
		if message.Method == "" {
			continue
		}
		if err := turn.take(message); err != nil {
			return fail(err)
		}
	}
	if !result.Done {
		if err := scanner.Err(); err != nil {
			return fail(err)
		}
		return fail(errors.New("provider cli ended without a completed turn"))
	}
	result.EvalDuration = time.Since(start).Nanoseconds()
	return result, nil
}

// codexServing remembers, for each configured command, whether it offers an app server.
var codexServing sync.Map

// codexServes asks the configured codex once whether it has an app server that listens on its standard streams.
// the question is its own help text, so nothing is sent to a model and a program that is not codex is not started
// as a server it does not have.
func codexServes(ctx context.Context, command, environment []string) bool {
	key := strings.Join(command, "\x00")
	if known, ok := codexServing.Load(key); ok {
		return known.(bool)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command[0], append(append([]string(nil), command[1:]...), "app-server", "--help")...)
	cmd.Env = environment
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if ctx.Err() != nil {
		// an answer that did not come says nothing about the next time.
		return false
	}
	serves := err == nil && bytes.Contains(output, []byte("--listen"))
	codexServing.Store(key, serves)
	return serves
}

// codexMessage is one line of the app server: an answer to a request, a notification, or a request of its own.
type codexMessage struct {
	ID     *json.RawMessage `json:"id"`
	Method string           `json:"method"`
	Params json.RawMessage  `json:"params"`
	Result json.RawMessage  `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// codexTurn gathers what one turn streams.
type codexTurn struct {
	result *ollama.Response
	emit   func(ollama.Response)
	// streamed names the items whose text arrived in pieces, so their completed form is not added again.
	streamed map[string]bool
}

// take reads one notification of a turn into the reply.
func (t *codexTurn) take(message codexMessage) error {
	if message.ID != nil {
		// the server asks for something only when codex wants to act itself: an approval, a tool, a login.
		return errors.New("cli attempted native tools; use wraith command requests instead")
	}
	var event struct {
		Delta string `json:"delta"`
		Item  struct {
			ID      string   `json:"id"`
			Type    string   `json:"type"`
			Text    string   `json:"text"`
			Summary []string `json:"summary"`
			// a reasoning item lists text here; a user message lists parts of another shape.
			Content   json.RawMessage `json:"content"`
			Started   int64           `json:"startedAtMs"`
			Completed int64           `json:"completedAtMs"`
		} `json:"item"`
		ItemID string `json:"itemId"`
		Retry  bool   `json:"willRetry"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
		Usage struct {
			Last struct {
				Input  int `json:"inputTokens"`
				Output int `json:"outputTokens"`
			} `json:"last"`
		} `json:"tokenUsage"`
		Turn struct {
			Status string `json:"status"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"turn"`
	}
	if len(message.Params) > 0 {
		if err := json.Unmarshal(message.Params, &event); err != nil {
			return fmt.Errorf("invalid codex %s: %w", message.Method, err)
		}
	}

	chunk := ollama.Response{}
	switch message.Method {
	case "item/started":
		if !known(event.Item.Type) {
			return errors.New("cli attempted native tools; use wraith command requests instead")
		}
		chunk.Thinks = event.Item.Type == "reasoning"
	case "item/agentMessage/delta":
		t.streamed[event.ItemID] = true
		chunk.Message.Content = event.Delta
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		t.streamed[event.ItemID] = true
		chunk.Message.Thinking = event.Delta
	case "item/reasoning/summaryPartAdded":
		if t.result.Message.Thinking != "" {
			chunk.Message.Thinking = "\n\n"
		}
	case "item/completed":
		if !known(event.Item.Type) {
			return errors.New("cli attempted native tools; use wraith command requests instead")
		}
		switch event.Item.Type {
		case "agentMessage":
			if !t.streamed[event.Item.ID] {
				chunk.Message.Content = event.Item.Text
			}
		case "reasoning":
			if !t.streamed[event.Item.ID] {
				var raw []string
				_ = json.Unmarshal(event.Item.Content, &raw)
				chunk.Message.Thinking = strings.Join(append(event.Item.Summary, raw...), "\n\n")
			}
			if spent := event.Item.Completed - event.Item.Started; event.Item.Started > 0 && spent > 0 {
				t.result.Message.Thought += spent
			}
		}
	case "thread/tokenUsage/updated":
		t.result.PromptCount, t.result.EvalCount = event.Usage.Last.Input, event.Usage.Last.Output
	case "error":
		if !event.Retry {
			return fmt.Errorf("codex: %s", brief(event.Error.Message))
		}
	case "turn/completed":
		switch {
		case event.Turn.Error != nil:
			return fmt.Errorf("codex: %s", brief(event.Turn.Error.Message))
		case event.Turn.Status != "completed":
			return errors.New("codex reported a failed turn; check cli authentication and configuration")
		}
		t.result.Done, t.result.Reason = true, "stop"
	}

	t.result.Message.Content += chunk.Message.Content
	t.result.Message.Thinking += chunk.Message.Thinking
	if len(t.result.Message.Content)+len(t.result.Message.Thinking) > 16<<20 {
		return errors.New("cli response exceeds 16 mib")
	}
	if t.emit != nil && (chunk.Message.Content != "" || chunk.Message.Thinking != "" || chunk.Thinks) {
		t.emit(chunk)
	}
	return nil
}

// known reports whether an item is one a turn may produce without codex acting by itself.
func known(kind string) bool {
	for _, allowed := range codexItems {
		if kind == allowed {
			return true
		}
	}
	return false
}

// brief keeps a provider's own words about a failure to one short line.
func brief(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > 240 {
		text = string(runes[:240]) + "…"
	}
	if text == "" {
		return "no reason given"
	}
	return text
}
