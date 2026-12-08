package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/vim"
)

// openModification opens a vim input field for command-change instructions.
func (a *App) openModification() {
	a.popup = &menu{Kind: "modify-command", Title: "modify command", Input: vim.New()}
}

// modificationKey sends what the user wants changed about a request, in the user's own words and nothing else.
// the request stays pending until that is sent: sending sets it aside with a notice that says so, and a draft
// given up brings the approval back.
func (a *App) modificationKey(k tea.KeyMsg) tea.Cmd {
	if a.proposal == nil {
		a.popup = nil
		return nil
	}

	if k.String() == "esc" && a.popup.Input.Mode == "normal" {
		return a.approve(*a.proposal)
	}

	if k.String() == "enter" || k.String() == a.Config.Keys["send"] {
		instructions := strings.TrimSpace(a.popup.Input.String())
		if instructions == "" {
			a.notice = "describe the change, then press enter · esc returns to the approval"
			return nil
		}
		if !a.onScreen() {
			// a conversation off screen has no draft to pass through: the notice and the words are queued together.
			a.Session.Messages = append(a.Session.Messages, session.Message{Role: "notice", Content: a.revision(*a.proposal)})
			a.popup, a.proposal = nil, nil
			a.queued = append(a.queued, instructions)
			return a.sendQueued()
		}
		if draft := a.Prompt.String(); draft != "" {
			instructions += "\n" + draft
		}
		a.popup, a.proposal.revising = nil, true
		a.held = &question{"command approval", a.approveProposal}
		a.Prompt.Set(instructions)
		a.focus = "prompt"
		return a.submit()
	}

	a.popup.Input.Key(k.String(), string(k.Runes))
	return nil
}

// revision is the notice that tells the model which request the user's next words ask it to change.
func (a *App) revision(p proposal) string {
	what := "command: " + a.Variables.Redact(p.Command)
	if p.Extension != nil {
		what = p.Extension.Definition.Name + " tool call"
	}
	return "the user did not run this request and asks for a change to it in the next message. " + what
}
