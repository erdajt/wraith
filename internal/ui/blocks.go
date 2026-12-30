package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// blockAction edits, previews or runs the selected block after an explicit user choice.
func (a *App) blockAction(action string) tea.Cmd {
	b := a.selectedBlock
	switch action {
	case "edit":
		return a.edit("block", b.Language, b.Text, -1)
	case "view":
		a.showText("block-preview", "code block", b.Text)
		a.popup.Hints = "esc returns"
	case "run":
		if a.demo {
			a.notice = "command execution is disabled in demo mode"
			return nil
		}
		if strings.Contains(b.Text, "wraith::") && editor.Extension(b.Language) != ".sh" {
			a.notice = "review substituted source in your editor before staging"
			return a.edit("block", b.Language, b.Text, -1)
		}

		path, command, err := editor.Stage(filepath.Join(a.Paths.Data, "snippets"), b.Language, b.Text)
		if err != nil {
			a.notice = err.Error()
			return nil
		}
		if command == "" {
			a.notice = "saved " + path + "; no interpreter mapped"
			return nil
		}
		return a.runOwn(command, "block")
	}
	return nil
}

// runOwn starts a command of the user's own. nobody else decides on it, no turn waits for it, and a request of the
// assistant that stands open stays as it is. files that are being saved or restored come first.
func (a *App) runOwn(command, source string) tea.Cmd {
	if a.historyWork != nil {
		a.deferred = append(a.deferred, deferredChange{key: "run " + session.ID(), said: "your command", apply: func() tea.Cmd { return a.runOwn(command, source) }})
		a.notice = "your command starts once wraith is done with your files"
		return nil
	}

	settings, err := a.runSettings()
	if err == nil {
		command, err = settings.variables.Shell(command)
	}
	if err != nil {
		a.notice = "command cannot run: " + err.Error()
		return nil
	}

	record := runner.Record{
		ID: session.ID(), Session: a.Session.ID, Generation: a.turn(), Source: source, Command: command,
		Directory: settings.directory, Shell: settings.shell, Environment: settings.environment,
		Background: true, ShareOutput: a.sharesOwn(),
		CaptureLimit: a.Config.Execution.CaptureBytes, TailLimit: a.Config.Execution.TailBytes,
	}
	a.jobs.SetLimit(a.Config.Execution.MaxJobs)
	if err := a.jobs.Start(context.Background(), record, settings.timeout); err != nil {
		a.notice = "command launch: " + a.Variables.Redact(err.Error())
		return nil
	}

	a.ownStarted(record)
	return nil
}

// ownStarted shows the user what came of a command of their own, or lets the assistant wait for it where it is given
// the output.
func (a *App) ownStarted(record runner.Record) {
	record.Status = "starting"
	a.activeRun = record
	a.notice = "command running · " + shortID(record.ID) + " · /jobs shows live output"
	if record.ShareOutput {
		a.agentStopped = false
		a.progressed()
	} else if a.popup == nil {
		a.showRun(record, "")
	}
}

// suggested lists the commands the assistant suggested and that can still be run, oldest first.
// other fences are source, data or output and are never offered.
func (a *App) suggested() []any {
	items := []any{}
	for mi := range a.Session.Messages {
		if a.Session.Messages[mi].Role != "assistant" {
			continue
		}
		for bi, b := range editor.Blocks(a.messageAt(mi)) {
			if !b.Suggested() {
				continue
			}
			first, _, _ := strings.Cut(strings.TrimSpace(b.Text), "\n")
			items = append(items, map[string]any{
				"id": fmt.Sprintf("%d:%d", mi, bi), "number": len(items) + 1, "language": b.Language, "first": first, "text": b.Text,
				"message": mi, "answer": turn(a.Session.Messages, mi), "selected": mi == a.selected,
			})
		}
	}
	return items
}

// actOnBlock edits, runs or shows the suggested command an extension named by its id.
func (a *App) actOnBlock(id, action string) tea.Cmd {
	var mi, bi int
	if _, err := fmt.Sscanf(id, "%d:%d", &mi, &bi); err != nil || mi < 0 || mi >= len(a.Session.Messages) {
		a.notice = "that command is no longer in the conversation"
		return nil
	}
	blocks := editor.Blocks(a.messageAt(mi))
	if bi < 0 || bi >= len(blocks) || !blocks[bi].Suggested() {
		a.notice = "that command is no longer in the conversation"
		return nil
	}
	a.selectedBlock = blocks[bi]
	return a.blockAction(action)
}
