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
	window    string
	archives  int
	editor    bool
	restore   bool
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

	_, refusal := a.promptRestore(index)
	a.offerFork(index, refusal)
	return nil
}

// promptRestore finds where a prompt's captured files go back to, or says why they cannot.
func (a *App) promptRestore(index int) (uint64, string) {
	checkpoint := a.Session.Messages[index].Checkpoint
	reason := ""
	switch {
	case checkpoint == nil || checkpoint.Boundary == 0:
		reason = "wraith has no file record for this prompt"
	case checkpoint.Root != a.Session.ID:
		reason = "this prompt was copied from another conversation"
	case checkpoint.Unavailable == "file-writers-active":
		reason = "a command or file edit was still running when this prompt was sent"
	case checkpoint.Unavailable == "file-recovery-required":
		reason = "file recovery was unfinished when this prompt was sent"
	case checkpoint.Unavailable != "":
		reason = "wraith has no file record for this prompt"
	default:
		return checkpoint.Boundary, ""
	}
	return 0, "files cannot be restored: " + reason
}

// offerFork shows the edit choices, leaving out file restoration when it was refused.
func (a *App) offerFork(index int, refusal string) {
	request := &promptFork{owner: a.conversation, input: a.Prompt, id: workspaceMessageID(a.Session, index), draft: a.Prompt.String(), window: a.focusedWindow(), archives: len(a.Session.Archives)}
	if _, ok := a.forkTarget(request); !ok {
		return
	}

	items := []item{
		{"edit in draft · keep files", "draft", "earlier messages are copied; the original conversation stays saved"},
		{"edit in editor · keep files", "editor", "open the configured editor; saving leaves an unsent draft"},
	}
	if refusal == "" {
		items = append(items,
			item{"edit in draft · restore files", "restore", "undo recorded changes since then"},
			item{"edit in editor · restore files", "restore-editor", "the same, then open your editor"})
	}
	items = append(items, item{"cancel", "cancel", "keep this conversation and draft"})
	a.popup = &menu{Kind: "fork", Title: "edit this prompt in a new conversation?", About: refusal, Fork: request, Items: items}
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
	if request.restore {
		boundary, refusal := a.promptRestore(index)
		if refusal != "" {
			a.notice = refusal
			return nil
		}
		return a.startRestoration(restoreSelection{boundary: boundary}, request, a.Config.Execution.FileHistoryBytes, a.Config.Execution.FileHistoryRecords)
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

// focusedWindow is the extension window with the user's focus, if any.
func (a *App) focusedWindow() string {
	if view := a.focusedSurfaceView(); view != nil {
		return view.window.ID
	}
	return ""
}

// forkReady reports whether an edit that waited for its files may still take the screen.
func (a *App) forkReady(operation *historyOperation) bool {
	window := a.focusedWindow()
	if a.inputOpen() || a.shellFocused() || window != "" && window != operation.undo.fork.window {
		return false
	}
	return operation.owner == a.conversation && a.undoOwnerCurrent(operation) && len(a.deferred) == 0 && a.undoQuiescent()
}

// continueFork opens the edited prompt once its files are back, unless newer work took their place.
func (a *App) continueFork(operation *historyOperation, restored string) tea.Cmd {
	work := operation.undo
	if work.fork == nil || work.finish.abandon || operation.owner != a.conversation || !a.undoOwnerCurrent(operation) {
		return nil
	}

	var cmd tea.Cmd
	if a.forkReady(operation) {
		request := *work.fork
		request.restore = false
		cmd = a.forkPrompt(&request, true)
	}
	if a.notice != restored {
		restored += " · " + a.notice
	}
	if a.Session.ID == work.ownerSession {
		restored += " · edit the prompt again to open it"
	}
	a.notice = restored
	return cmd
}

// refuseFork returns to the edit choices that keep files and says why restoring them was refused.
func (a *App) refuseFork(operation *historyOperation, refusal string) {
	if operation.undo.fork == nil || !a.forkReady(operation) {
		return
	}

	notice := a.notice
	if index, ok := a.forkTarget(operation.undo.fork); ok {
		a.offerFork(index, a.Variables.Redact(operation.undo.values.Redact(refusal)))
	}
	a.notice = notice
}
