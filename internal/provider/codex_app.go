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
	"slices"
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
// piece by piece as the model writes them. a turn may hold several messages; each starts a paragraph of
// the reply, so a request block that follows a remark begins on a line of its own.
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
	} else {
		// codex tells the model its own sandbox is read-only. that is true of codex's tools, which are off, and
		// says nothing about what the user's workspace runs when asked.
		system = append(system, "The sandbox, approval policy and filesystem access that codex reports describe codex's own tools, which are switched off in this workspace. They do not limit the task: whatever has to be read, written, deleted or run is done by the user's workspace when you ask for it the way these instructions describe. Never refuse or hand the user a command to run themselves because the codex sandbox is read-only.")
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

	argv := append(append([]string(nil), cfg.Command[1:]...), "app-server")
	for _, feature := range codexDisabled(ctx, cfg.Command, environment) {
		argv = append(argv, "--disable", feature)
	}
	// no connector of the user's own codex is started either: what the assistant does goes through wraith.
	// nor are the instruction files of the user's directory read in: the instructions are wraith's.
	argv = append(argv, "-c", "web_search=\"disabled\"", "-c", "apps._default.enabled=false", "-c", "mcp_servers={}", "-c", "project_doc_max_bytes=0")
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

	// codex tells the model the thread's directory. it is where the user's commands run, the same in every turn:
	// the scratch directory this process runs in is new each time, and a model told of it takes it for the
	// user's and corrects itself with every reply.
	where := req.Directory
	if where == "" {
		where = dir
	}
	thread := map[string]any{"ephemeral": true, "cwd": where, "sandbox": "read-only", "approvalPolicy": "never", "baseInstructions": strings.Join(system, "\n\n")}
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
	corrected := 0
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
		err := turn.take(message)
		var own *codexOwnTool
		if errors.As(err, &own) && corrected < 2 && turn.id != "" {
			// codex reached for a tool of its own. the turn is stopped and the model is told once more what it
			// has here, so the reply carries on instead of ending in an error.
			corrected++
			if message.ID != nil {
				refusal := map[string]any{"id": message.ID, "error": map[string]any{"code": -32601, "message": "wraith does not offer this"}}
				if err := encoder.Encode(refusal); err != nil {
					return fail(err)
				}
			}
			turn.stopping, turn.refused = true, own.name
			stop := map[string]any{"id": 10 + corrected, "method": "turn/interrupt", "params": map[string]string{"threadId": started.Thread.ID, "turnId": turn.id}}
			if err := encoder.Encode(stop); err != nil {
				return fail(err)
			}
			continue
		}
		if err != nil {
			return fail(err)
		}
		if turn.stopped {
			turn.stopping, turn.stopped, turn.id = false, false, ""
			input["input"] = []map[string]string{{"type": "text", "text": session.Frame("wraith stopped a tool call (" + turn.refused + "): codex's own tools and connectors are not available in this workspace, and nothing was done. carry on with the task using only what wraith offers. to run a command, write a wraith command request.")}}
			if err := encoder.Encode(map[string]any{"id": 20 + corrected, "method": "turn/start", "params": input}); err != nil {
				return fail(err)
			}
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

// codexTools are the features that give codex a tool, a connector or code of its own to run. wraith turns off
// the ones the installed codex knows, so the assistant acts only through wraith.
var codexTools = []string{
	"shell_tool", "unified_exec", "apps", "plugins", "remote_plugin", "browser_use", "browser_use_external", "in_app_browser",
	"in_app_local_automation", "computer_use", "image_generation", "multi_agent", "goals", "sleep_tool", "hooks", "js_repl",
}

// codexFeatures remembers, for each configured command, which of those features it has.
var codexFeatures sync.Map

// codexDisabled lists the features to turn off for the configured codex. a name codex does not know stops it
// from starting, so only the ones it lists itself are named; the shell is always one of them.
func codexDisabled(ctx context.Context, command, environment []string) []string {
	key := strings.Join(command, "\x00")
	if known, ok := codexFeatures.Load(key); ok {
		return known.([]string)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command[0], append(append([]string(nil), command[1:]...), "features", "list")...)
	cmd.Env = environment
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	disabled := []string{"shell_tool"}
	if ctx.Err() != nil {
		// an answer that did not come says nothing about the next time.
		return disabled
	}
	if err == nil {
		for _, line := range strings.Split(string(output), "\n") {
			fields := strings.Fields(line)
			// a line is a name, a stage and whether it is on; a feature codex has removed is not named again.
			if len(fields) < 3 || fields[0] == "shell_tool" || fields[1] == "removed" || !slices.Contains(codexTools, fields[0]) {
				continue
			}
			disabled = append(disabled, fields[0])
		}
	}
	codexFeatures.Store(key, disabled)
	return disabled
}

// codexOwnTool is codex reaching for something of its own: a tool, a connector, an approval.
type codexOwnTool struct{ name string }

func (e *codexOwnTool) Error() string {
	return "codex used a tool of its own (" + e.name + ") that wraith does not offer; use wraith command requests instead"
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
	// id is the turn that runs. stopping is set while a turn that reached for a tool of its own is being
	// ended, stopped once it has ended, and refused names what it reached for.
	id       string
	stopping bool
	stopped  bool
	refused  string
}

// take reads one notification of a turn into the reply.
func (t *codexTurn) take(message codexMessage) error {
	if t.stopping {
		// nothing a turn being ended says is part of the reply.
		t.stopped = t.stopped || message.Method == "turn/completed"
		return nil
	}
	if message.ID != nil {
		// the server asks for something only when codex wants to act itself: an approval, a tool, a login.
		return &codexOwnTool{message.Method}
	}
	var event struct {
		Delta string `json:"delta"`
		Item  struct {
			ID      string   `json:"id"`
			Type    string   `json:"type"`
			Tool    string   `json:"tool"`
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
			ID     string `json:"id"`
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
	case "turn/started":
		t.id = event.Turn.ID
	case "item/started":
		if !known(event.Item.Type) {
			return &codexOwnTool{strings.TrimSpace(event.Item.Type + " " + event.Item.Tool)}
		}
		chunk.Thinks = event.Item.Type == "reasoning"
		if event.Item.Type == "agentMessage" && t.result.Message.Content != "" && !strings.HasSuffix(t.result.Message.Content, "\n\n") {
			chunk.Message.Content = "\n\n"
		}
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
			return &codexOwnTool{strings.TrimSpace(event.Item.Type + " " + event.Item.Tool)}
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
