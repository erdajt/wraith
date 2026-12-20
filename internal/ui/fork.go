package ui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/vim"
)

type promptFork struct {
	owner     *conversation
	input     *vim.Buffer
	id, draft string
	archives  int
	editor    bool
}

// editMessage opens the same guarded choice for native and extension entry points.
func (a *App) editMessage(id string) tea.Cmd {
	index, ok := a.messageIndex(id)
	if !ok {
		a.notice = "message is no longer available for editing"
		return nil
	}

	return a.confirmFork(index)
}

// confirmFork asks whether to fork the conversation before editing a user message.
func (a *App) confirmFork(index int) tea.Cmd {
	if index < 0 || index >= len(a.Session.Messages) {
		a.notice = "message is no longer available for editing"
		return nil
	}

	request := &promptFork{owner: a.conversation, input: a.Prompt, id: workspaceMessageID(a.Session, index), draft: a.Prompt.String(), archives: len(a.Session.Archives)}
	if _, ok := a.forkTarget(request); !ok {
		return nil
	}

	a.popup = &menu{Kind: "fork", Title: "edit this prompt in a new conversation?", Fork: request, Items: []item{
		{"edit in draft · keep files", "draft", "earlier messages are copied; the original conversation stays saved"},
		{"edit in editor · keep files", "editor", "open the configured editor; saving leaves an unsent draft"},
		{"cancel", "cancel", "keep this conversation and draft"},
	}}
	return nil
}

// forkTarget checks both the selected content and the input that may be replaced.
func (a *App) forkTarget(request *promptFork) (int, bool) {
	if request == nil || a.conversation != request.owner || a.Prompt != request.input || a.Prompt.String() != request.draft || len(a.Session.Archives) != request.archives {
		a.notice = "editing cancelled · the conversation or draft changed"
		return 0, false
	}

	index, ok := a.messageIndex(request.id)
	if !ok || a.demo || len(a.queued) > 0 || a.Session.Messages[index].Role != "user" || a.Session.Messages[index].Notice() {
		a.notice = "message is no longer available for editing"
		return 0, false
	}

	if a.conversation != a.root() || a.Session.Parent != "" {
		a.notice = "edit prompts in your own conversation · /resume returns to it"
		return 0, false
	}

	for _, child := range a.background {
		if child.Session.Parent == a.Session.ID {
			a.notice = "wait for this conversation's agents to finish, or stop them before editing its prompts"
			return 0, false
		}
	}

	return index, true
}

// forkPrompt saves the original session and opens the selected prompt in a new branch.
func (a *App) forkPrompt(request *promptFork, replace bool) tea.Cmd {
	index, ok := a.forkTarget(request)
	if !ok {
		return nil
	}

	if request.draft != "" && !replace {
		a.popup = &menu{Kind: "fork-draft", Title: "replace your current draft?", Fork: request, Items: []item{
			{"cancel · keep current draft", "cancel", "return without changes"},
			{"view current draft", "view", "read it fullscreen before deciding"},
			{"save with original and replace", "replace", "the original conversation keeps this draft in /resume"},
		}}
		a.showPreview("fork-draft-preview", "current draft · :q returns to edit choices", request.draft)
		return nil
	}

	if a.busy {
		return a.afterStop("fork", "editing the message", func() tea.Cmd { return a.forkPrompt(request, replace) })
	}

	original := a.Session.Clone()
	if request.draft != "" {
		original.Draft = request.draft
	}
	if err := a.Store.Save(original); err != nil {
		a.notice = err.Error()
		return nil
	}

	branch := original.Clone()
	branch.ID = session.ID()
	branch.FileHistory = ""
	branch.Title, branch.Named = "fork · "+original.Title, true
	branch.Created = time.Now().UTC()
	branch.Draft = original.Messages[index].Content
	branch.Messages = branch.Messages[:index]
	branch.SharedRuns = nil
	branch.DeliveredRuns = nil
	branch.Agents = nil
	branch.Usage = session.Usage{}
	branch.Declines = 0
	if err := a.Store.Save(branch); err != nil {
		a.notice = err.Error()
		return nil
	}

	a.decision = nil
	a.remapConversation(a.Session.Messages, branch.Messages)
	a.discardEditor()
	a.drafts, a.inspection = nil, nil
	a.cancelAdmission()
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
		return nil
	}

	if request.editor {
		return a.edit("draft", "", "", -1)
	}
	return nil
}
