package ui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// confirmFork asks whether to fork the conversation before editing a user message.
func (a *App) confirmFork(index int) tea.Cmd {
	a.forkIndex = index
	a.popup = &menu{Kind: "fork", Title: "fork conversation before this message?", Items: []item{
		{"yes · edit this prompt", "yes", "newer messages are removed from the fork; original stays saved"},
		{"no · keep this conversation", "no", "return without changes"},
	}}
	return nil
}

// forkPrompt saves the original session and opens the selected prompt in a new branch.
func (a *App) forkPrompt() tea.Cmd {
	index := a.forkIndex
	if a.busy && a.onScreen() && !a.demo {
		// the fork replaces what the assistant is answering, so the answer is stopped first.
		return a.afterStop("fork", "editing the message", a.forkPrompt)
	}
	if a.demo || a.busy || len(a.queued) > 0 || index < 0 || index >= len(a.Session.Messages) || a.Session.Messages[index].Role != "user" || a.Session.Messages[index].Notice() {
		a.notice = "message is no longer available for editing"
		return nil
	}

	original := a.Session.Clone()
	if err := a.Store.Save(original); err != nil {
		a.notice = err.Error()
		return nil
	}

	branch := original.Clone()
	branch.ID = session.ID()
	branch.Title, branch.Named = "fork · "+original.Title, true
	branch.Created = time.Now().UTC()
	branch.Draft = original.Messages[index].Content
	branch.Messages = branch.Messages[:index]
	branch.SharedRuns = nil
	branch.DeliveredRuns = nil
	branch.Usage = session.Usage{}
	branch.Declines = 0
	if err := a.Store.Save(branch); err != nil {
		a.notice = err.Error()
		return nil
	}
	a.remapConversation(a.Session.Messages, branch.Messages)
	a.Session = branch
	a.resetPrompt(branch.Draft)
	a.Prompt.Mode = "normal"
	a.Prompt.Pos = 0
	a.focus = "prompt"
	a.follow = true
	a.selected = max(0, index-1)
	a.chatCursor = -1
	a.visualMode = ""
	a.agentSteps, a.agentReads, a.pendingTool, a.further = 0, 0, nil, nil
	a.generation, a.agentStopped = "", true
	a.dropHeld()
	a.proposal = nil
	a.notice = "fork opened · edit the draft, then :w or " + a.Config.Keys["send"] + " sends · original is in /resume"

	if err := a.refreshVariables(); err != nil {
		a.notice = err.Error()
	}
	return nil
}
