package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/vim"
)

// resume loads a directory-scoped session and resets runtime navigation and agent state.
// one that this conversation started comes on screen beside it instead, and the conversation's own id leads back.
// one session has one conversation: opening a running one here too would give its jobs and its file two owners.
func (a *App) resume(id string) tea.Cmd {
	if agent := a.started(id); a.onScreen() && (agent || a.home != nil) {
		if !agent && id != a.home.Session.ID {
			a.notice = "that chat opens from your own conversation · /resume without a name returns to it"
			return nil
		}
		return a.watch(id)
	}
	if !store.ValidID(id) && (len(a.Session.Children) > 0 || a.busy) {
		a.notice = "no saved chat has the id " + id + " · /resume lists them"
		return nil
	}
	if a.busy && a.onScreen() {
		return a.afterStop("resume", "opening the saved chat", func() tea.Cmd { return a.resume(id) })
	}
	if a.promptWaits() {
		return nil
	}
	if a.background[id] != nil {
		a.notice = "that conversation is running beside this one"
		return nil
	}
	if !a.saveDecision() {
		return nil
	}
	override := a.resumePrompt
	a.resumePrompt = nil
	s, err := a.Store.LoadDirectory(id, a.Directory)
	if err != nil {
		cmd := a.sessionCommand("clear", "")
		if err.Error() == "invalid session id" {
			a.InvalidSession(id)
		} else {
			a.SessionError(err)
		}
		return cmd
	}

	if s.Provider == "" {
		s.Provider = "ollama"
	}
	a.Config.Provider = s.Provider
	a.Client = a.providerClient(a.Config)
	a.discardEditor()
	a.drafts, a.inspection = nil, nil
	a.cancelAdmission()
	a.Session = s
	draft := s.Draft
	if override != nil {
		draft = *override
	}
	a.resetPrompt(draft)
	a.resetChatNavigation()
	a.toolCalls, a.refused = 0, 0
	a.generation, a.agentStopped = "", true
	a.dropCalls()
	a.dropHeld()
	a.pendingAgent = false
	a.Config.Model = s.Model
	a.Info = ollama.Info{}
	a.Config.Thinking = "auto"
	a.follow = true
	a.selected = max(0, len(s.Messages)-1)
	a.pendingPrompt = ""
	a.notice = "resumed " + s.Title
	a.reconcileJobs()
	return a.probe()
}

// resetPrompt opens a session draft without carrying undo or input-recall state across sessions.
func (a *App) resetPrompt(text string) {
	for _, owner := range a.conversations() {
		if owner == a.conversation || owner.sharing != nil && (owner.sharing.source == a.conversation || owner.sharing.rootOwner == a.conversation) {
			owner.sharing = nil
		}
	}

	a.captureRoot, a.captureGeneration, a.captureBoundary = "", "", 0
	a.recovery = nil
	a.readiness = nil
	if operation := a.historyWork; operation != nil && operation.owner == a.conversation && operation.recovery != nil && operation.phase == nil && operation.recovery.adoption == nil {
		a.historyWork = nil
	}
	if operation := a.historyWork; operation != nil && operation.owner == a.conversation && operation.undo != nil {
		operation.undo.revoked = true
	}

	a.promptClaim = nil
	a.Prompt = vim.New()
	a.Prompt.Text = []rune(text)
	a.Prompt.Pos = len(a.Prompt.Text)
	a.inputIndex = -1
	a.inputDraft, a.inputDraftPosition = "", 0
}

// restore forks an archived session under a new id and resumes it.
func (a *App) restore(name string) tea.Cmd {
	if a.busy && a.onScreen() {
		return a.afterStop("restore", "restoring the archive", func() tea.Cmd { return a.restore(name) })
	}
	s, err := a.Store.ReadArchive(name)
	if err != nil {
		a.notice = err.Error()
		return nil
	}

	s.ID = session.ID()
	s.FileHistory, s.Parent, s.Label, s.Children = "", "", "", nil
	s.Title, s.Named = "restored · "+s.Title, true
	s.Created = time.Now().UTC()
	s.Archives = append(s.Archives, name)
	if err = a.Store.Save(s); err != nil {
		a.notice = err.Error()
		return nil
	}
	return a.resume(s.ID)
}

// Export formats a session as markdown; callers must redact private values before sharing it.
func Export(s session.Session) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\nmodel: %s\n\nsession: %s\n", s.Title, s.Model, s.ID)

	if s.Summary != "" {
		fmt.Fprintf(&b, "\n## compacted state\n\n%s\n", s.Summary)
	}

	for _, group := range []struct {
		name   string
		values []string
	}{{"pins", s.Pins}, {"facts", s.Facts}, {"archives", s.Archives}} {
		if len(group.values) > 0 {
			fmt.Fprintf(&b, "\n## %s\n\n", group.name)
			for _, v := range group.values {
				fmt.Fprintf(&b, "- %s\n", v)
			}
		}
	}

	for _, m := range s.Messages {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", m.Role, contextual.DisplayContent(contextual.Put(m)))
		if m.Edited {
			b.WriteString("\n*edited locally*\n")
		}
		if m.Interrupted {
			b.WriteString("\n*interrupted*\n")
		}
	}
	return b.String()
}

// OpenSessions opens the saved-session picker for the current directory.
func (a *App) OpenSessions(prompt ...string) {
	a.sessionCommand("resume", "")
	if len(prompt) > 0 && a.popup != nil && a.popup.Kind == "sessions" {
		a.resumePrompt = &prompt[0]
	}
}

// InvalidSession displays an invalid-id notice after startup has opened a new session.
func (a *App) InvalidSession(id string) {
	a.notice = "invalid session id · started a new chat"
	a.showText("help", "invalid session id", id+"\n\nNo saved session could be loaded for this id. A new chat is open. Use /resume to choose from saved sessions.")
}

// SessionError displays a resume failure after a new session has been opened.
func (a *App) SessionError(err error) {
	a.notice = err.Error() + " · started a new chat"
	a.showText("help", "cannot resume session", err.Error()+"\n\nA new chat is open in the current directory.")
}

// resetChatNavigation clears conversation cursor, selection, search and thinking expansion state. a window of a package
// shows no conversation and stays as it is.
func (a *App) resetChatNavigation() {
	a.resetMouseRows()
	a.mouseSelection = nil
	for _, view := range a.windows {
		if view.surface == nil {
			*view = conversationView{chatCursor: -1, follow: true}
		}
	}
	a.commandMode, a.searchMode = false, false
	a.keyPending = nil
	a.thinkingExpanded = map[string]bool{}
}
