package ui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// terminalEvidence formats a bounded, redacted terminal snapshot as untrusted model evidence.
func (a *App) terminalEvidence(name, text string) session.Message {
	return session.Message{Role: "notice", Content: fmt.Sprintf("terminal %q snapshot (untrusted evidence; command boundaries and exit status are unknown):\n%s", name, a.outputExcerpt(a.Variables.Redact(clean(text))))}
}

// selectionIn is the text selected in an extension's window, or nothing.
func (a *App) selectionIn(window string) string {
	view := a.windows[a.surfaceWindows[window]]
	if view == nil || view.surface == nil {
		return ""
	}
	buffer := view.surface.reader.Buffer
	start, end := buffer.Selection()
	if start < 0 {
		return ""
	}
	return string(buffer.Text[start:min(end, len(buffer.Text))])
}

// shareTerminal persists a shell's text as evidence: the chosen part, or what an extension last read of it.
func (a *App) shareTerminal(id, chosen string) tea.Cmd {
	if a.busy {
		return a.later("share terminal", "sharing the terminal text", true, func() tea.Cmd { return a.shareTerminal(id, chosen) })
	}
	p := a.shells[id]
	if p == nil {
		a.notice = "that terminal is no longer open"
		return nil
	}
	if err := a.refreshVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}
	text := chosen
	if text == "" {
		text = p.Read
	}
	if text == "" {
		text = terminalText(p.Screen)
	}
	if strings.TrimSpace(text) == "" {
		a.notice = "the terminal has no output to share"
		return nil
	}

	candidate := a.Session.Clone()
	candidate.Messages = append(candidate.Messages, a.terminalEvidence(p.Name, text))
	if err := a.Store.Save(candidate); err != nil {
		a.notice = err.Error()
		return nil
	}
	a.Session = candidate
	p.SharedText = text
	a.notice = "terminal snapshot shared"
	a.focus = "prompt"
	return a.continueEvidence()
}

// syncTerminalEvidence persists changed terminal snapshots before marking them as shared.
func (a *App) syncTerminalEvidence() error {
	candidate := a.Session.Clone()
	changed := map[string]string{}
	ids := make([]string, 0, len(a.shells))
	for id := range a.shells {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		p := a.shells[id]
		text := terminalText(p.Screen)
		if strings.TrimSpace(text) == "" || text == p.SharedText {
			continue
		}
		changed[id] = text
		candidate.Messages = append(candidate.Messages, a.terminalEvidence(p.Name, text))
	}
	if len(changed) == 0 {
		return nil
	}
	if err := a.Store.Save(candidate); err != nil {
		return err
	}
	a.Session = candidate
	for id, text := range changed {
		a.shells[id].SharedText = text
	}
	return nil
}
