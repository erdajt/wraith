package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
)

type claudeModel struct {
	Name    string   `json:"value"`
	Label   string   `json:"displayName"`
	Detail  string   `json:"description"`
	Efforts []string `json:"supportedEffortLevels"`
}

var claudeCatalogs = struct {
	sync.Mutex
	known map[string][]claudeModel
}{known: map[string][]claudeModel{}}

// claudeCatalog asks the claude cli which models it offers, once for each command line.
// the cli answers its initialize request with the list its own picker shows; no prompt is sent.
func claudeCatalog(ctx context.Context, profile config.Provider) ([]claudeModel, error) {
	key := strings.Join(profile.Command, "\x00")
	claudeCatalogs.Lock()
	defer claudeCatalogs.Unlock()
	if models, ok := claudeCatalogs.known[key]; ok {
		return models, nil
	}
	models, err := claudeInitialize(ctx, profile)
	if err != nil {
		return nil, fmt.Errorf("claude model discovery: %w", err)
	}
	claudeCatalogs.known[key] = models
	return models, nil
}

// claudeInitialize starts the cli in an empty directory, reads the models from its initialize answer and ends it.
func claudeInitialize(ctx context.Context, profile config.Provider) ([]claudeModel, error) {
	if len(profile.Command) == 0 {
		return nil, errors.New("cli command is empty")
	}
	dir, err := os.MkdirTemp("", "wraith-provider-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	argv := append(append([]string(nil), profile.Command[1:]...), "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--safe-mode", "--tools", "", "--disallowedTools", "mcp__*", "--disable-slash-commands")
	cmd := exec.CommandContext(ctx, profile.Command[0], argv...)
	cmd.Dir, cmd.Env, cmd.Stderr = dir, profile.Environment, io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() { cancel(); _ = cmd.Wait() }()

	if _, err := io.WriteString(stdin, `{"type":"control_request","request_id":"wraith-models","request":{"subtype":"initialize"}}`+"\n"); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var reply struct {
			Type     string `json:"type"`
			Response struct {
				Subtype  string `json:"subtype"`
				Error    string `json:"error"`
				Response struct {
					Models []claudeModel `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(scanner.Bytes(), &reply) != nil || reply.Type != "control_response" {
			continue
		}
		if reply.Response.Subtype != "success" || len(reply.Response.Response.Models) == 0 {
			return nil, errors.New("the cli listed no models " + reply.Response.Error)
		}
		return reply.Response.Response.Models, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, io.ErrUnexpectedEOF
}

// thinkingLevels turns effort names into picker values, with on and off as the booleans they are.
func thinkingLevels(efforts []string) []any {
	var values []any
	for _, effort := range efforts {
		switch effort {
		case "on":
			values = append(values, true)
		case "off":
			values = append(values, false)
		default:
			values = append(values, effort)
		}
	}
	return values
}

// claudeEntries lists the cli's models with the levels each one takes.
func claudeEntries(models []claudeModel) []ollama.Model {
	entries := make([]ollama.Model, 0, len(models))
	for _, model := range models {
		entry := ollama.Model{Name: model.Name, Label: model.Label}
		entry.Thinking.Values = thinkingLevels(model.Efforts)
		entries = append(entries, entry)
	}
	return entries
}
