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
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// CLI runs a provider cli in a temporary directory with native tools disabled.
// the cli tells its model that directory, so the request says it is scratch space and not where the user works,
// and a reply that names it all the same is given the user's directory in its place.
func CLI(ctx context.Context, cfg config.Provider, req ollama.Request, emit func(ollama.Response)) (ollama.Response, error) {
	return inScratch(req.Directory, emit, func(dir string, emit func(ollama.Response)) (ollama.Response, error) {
		return cliIn(ctx, cfg, req, dir, emit)
	})
}

// inScratch runs a cli's turn in a directory that is new for the reply and removed after it. wherever the reply
// names that directory, the user's own stands instead: a path the model took from its surroundings never reaches
// a command or an agent.
func inScratch(directory string, emit func(ollama.Response), turn func(string, func(ollama.Response)) (ollama.Response, error)) (ollama.Response, error) {
	dir, err := os.MkdirTemp("", "wraith-provider-")
	if err != nil {
		return ollama.Response{Message: session.Message{Role: "assistant"}}, err
	}
	defer os.RemoveAll(dir)

	if directory == "" {
		directory = "."
	}
	names := []string{dir}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
		names = append([]string{real}, names...)
	}
	home := func(text string) string {
		for _, name := range names {
			text = strings.ReplaceAll(text, name, directory)
		}
		return text
	}
	result, err := turn(dir, func(piece ollama.Response) {
		piece.Message.Content, piece.Message.Thinking = home(piece.Message.Content), home(piece.Message.Thinking)
		if emit != nil {
			emit(piece)
		}
	})
	result.Message.Content, result.Message.Thinking = home(result.Message.Content), home(result.Message.Thinking)
	return result, err
}

// cliIn runs one turn of a provider cli in the scratch directory it is given.
// claude is asked for thinking summaries: without them the newer models keep the text and stream empty thinking pieces.
func cliIn(ctx context.Context, cfg config.Provider, req ollama.Request, dir string, emit func(ollama.Response)) (ollama.Response, error) {
	result := ollama.Response{Message: session.Message{Role: "assistant"}}

	if len(cfg.Command) == 0 {
		return result, errors.New("cli command is empty")
	}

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

	instructions := strings.Join(system, "\n\n")
	argv := append([]string(nil), cfg.Command...)
	if cfg.Kind == "codex-cli" {
		argv = append(argv, "exec", "--json", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config", "--sandbox", "read-only", "--disable", "shell_tool", "-c", "web_search=\"disabled\"", "-c", "apps._default.enabled=false", "-c", "developer_instructions="+strconv.Quote(instructions))
		if req.Options.Context > 0 {
			argv = append(argv, "-c", "model_context_window="+strconv.Itoa(req.Options.Context))
		}
		if req.Model != "" && req.Model != "default" {
			argv = append(argv, "--model", req.Model)
		}
		if effort, ok := req.Think.(string); ok {
			argv = append(argv, "-c", "model_reasoning_effort="+strconv.Quote(effort))
		}
		argv = append(argv, "-")
	} else {
		path := filepath.Join(dir, "system.txt")
		if err := os.WriteFile(path, []byte(instructions), 0600); err != nil {
			return result, err
		}

		argv = append(argv, "-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--safe-mode", "--tools", "", "--disallowedTools", "mcp__*", "--disable-slash-commands", "--system-prompt-file", path,
			"--settings", `{"showThinkingSummaries":true}`)
		if req.Model != "" && req.Model != "default" {
			argv = append(argv, "--model", req.Model)
		}
		if effort, ok := req.Think.(string); ok {
			argv = append(argv, "--effort", effort)
		}
	}

	input, err := json.Marshal(messages)
	if err != nil {
		return result, err
	}

	child, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(child, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = cfg.Environment
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	if cfg.APIKey != "" && cfg.KeyEnv != "" {
		cmd.Env = append(cmd.Env, cfg.KeyEnv+"="+cfg.APIKey)
	}

	cmd.Stdin = io.MultiReader(strings.NewReader("Continue this supplied conversation as the assistant. Use the supplied system instructions. "+scratch(req.Directory)+" Conversation JSON:\n"), bytes.NewReader(input))
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return result, err
	}

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return result, fmt.Errorf("start provider cli: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	thinking := thoughtClock{emit: emit}
	for scanner.Scan() {
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}

		if err = cliEvent(cfg.Kind, scanner.Bytes(), &result, emit); err == nil {
			thinking.observe(scanner.Bytes(), &result)
		}
		if err != nil {
			cancel()
			break
		}
	}

	if err == nil {
		err = scanner.Err()
	}
	if err != nil {
		cancel()
	}

	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err == nil {
		err = waitErr
	}
	if err == nil && !result.Done {
		err = errors.New("provider cli ended without a completed turn")
	}
	result.EvalDuration = time.Since(start).Nanoseconds()
	return result, err
}

// scratch tells a cli model that the directory it is started in is not the user's, and which one is.
func scratch(directory string) string {
	note := "The directory this session reports as its own is an empty scratch directory that is new for every reply and removed after it. It is not the user's working directory and nothing the user asks for runs in it: never name it, and never describe it as where commands run."
	if directory != "" {
		note += " The user's working directory, where what they ask for runs, is " + strconv.Quote(directory) + "."
	}
	return note
}
