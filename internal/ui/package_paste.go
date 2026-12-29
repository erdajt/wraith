package ui

import (
	"cmp"
	"errors"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// pasteKind puts a text of a package on the line of a shell, where the user sees it before running it.
const pasteKind = "terminals.paste"

// pasteTime is how long a shell may take to show an empty line before a text is taken back.
const pasteTime = 3 * time.Second

// startPaste hands a text to a shell. one that cannot say whether its line is empty gets nothing, unless the package
// asks for it all the same.
func (a *App) startPaste(state *workspaceQueryState) tea.Cmd {
	options := state.query.Options
	p, begun, _ := a.begun(options.Buffer)
	answer := func(result any, err error) tea.Cmd {
		return tea.Batch(begun, a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, result, err)}))
	}
	switch {
	case p == nil:
		return answer(nil, queryFailure{"not_found", "that terminal is no longer open"})
	case p.PTY == nil || p.Err != "":
		return answer(pasteResult("failed", cmp.Or(p.Err, "the shell is not running")), nil)
	case p.Pending != "" || p.PasteID != "":
		return answer(nil, queryFailure{"busy", "another command is being placed in that terminal"})
	}
	if err := a.refreshVariables(); err != nil {
		return answer(nil, errors.New(a.Variables.Redact(err.Error())))
	}
	text, err := a.Variables.Shell(options.Text)
	if err != nil {
		return answer(nil, queryFailure{"refused", a.Variables.Redact(err.Error())})
	}

	if p.PTY.Pastes == nil {
		if !options.Direct {
			return answer(pasteResult("manual", ""), nil)
		}
		data, err := stagedInput(text, p.Screen.Bracketed)
		if err != nil {
			return answer(nil, queryFailure{"refused", err.Error()})
		}
		if err := p.PTY.Write(data); err != nil {
			return answer(pasteResult("failed", err.Error()), nil)
		}
		return answer(pasteResult("sent", ""), nil)
	}
	id, err := p.PTY.QueuePaste(text)
	if err != nil {
		return answer(pasteResult("failed", err.Error()), nil)
	}
	p.PasteID, p.PasteCancelled, p.Paste = id, false, state
	timeout := pasteTimeoutMsg{Shell: options.Buffer, PTY: p.PTY, ID: id}
	return tea.Batch(begun, tea.Tick(pasteTime, func(time.Time) tea.Msg { return timeout }))
}

func pasteResult(status, reason string) map[string]any {
	result := map[string]any{"status": status}
	if reason != "" {
		result["reason"] = reason
	}
	return result
}

// answerPaste tells a package what became of its text and gives the shell its keys back.
func (a *App) answerPaste(p *pane, status, reason string) tea.Cmd {
	state := p.Paste
	if state == nil {
		return nil
	}
	p.Paste, p.PasteID, p.PasteCancelled = nil, "", false
	if status != "inserted" && status != "occupied" && status != "cancelled" {
		status, reason = "failed", cmp.Or(reason, status)
	}
	return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, pasteResult(status, reason), nil)})
}

// withdrawPaste takes a text back that no shell has put on its line. what became of it is still for the shell to say.
func (a *App) withdrawPaste(state *workspaceQueryState) {
	panes := append([]*pane{}, a.adrift...)
	for _, p := range a.shells {
		panes = append(panes, p)
	}
	for _, p := range panes {
		if p.Paste == state && p.PTY != nil {
			p.PTY.CancelPaste(p.PasteID)
			p.PasteCancelled = true
		}
	}
}
