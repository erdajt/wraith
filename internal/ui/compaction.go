package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/variables"
	"github.com/erdajt/wraith/internal/vim"
)

const compactNotesLimit = 2000

// startCompact compacts the conversation with no notes of the user's.
func (a *App) startCompact() tea.Cmd { return a.compactWith("") }

// compactWith compacts the conversation; notes are the user's words on what the memory must keep. a request that
// waits gets its dialog back when the compaction cannot start.
func (a *App) compactWith(notes string) tea.Cmd {
	cmd := a.beginCompact(notes)
	if !a.busy {
		return tea.Batch(cmd, a.reoffer())
	}
	return cmd
}

// beginCompact caches and archives the session before starting asynchronous compaction.
func (a *App) beginCompact(notes string) tea.Cmd {
	if a.admission != nil {
		a.notice = "a prompt is being prepared · retry or cancel it before compacting"
		return nil
	}
	if a.historyWork != nil && a.historyWork.undo != nil {
		a.pendingPrompt, a.notice = "", "files are being restored · compact once they are back"
		if a.historyWork.phase == nil {
			a.notice = historyUnresolved
		}
		return nil
	}
	if a.unsavedDecision() {
		return nil
	}
	notes = strings.TrimSpace(notes)
	if utf8.RuneCountInString(notes) > compactNotesLimit {
		a.notice = fmt.Sprintf("notes on what to keep take at most %d characters", compactNotesLimit)
		return nil
	}
	if a.onScreen() && a.loading {
		a.notice = "wait for model loading before compacting"
		return nil
	}
	if a.busy {
		a.notice = "an operation is already running"
		return nil
	}
	if a.demo {
		a.notice = "compaction is disabled in demo mode"
		return nil
	}
	if a.refusesToSend() {
		return nil
	}
	if err := a.openVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}

	s := a.Session.Clone()
	prompt, err := a.countedPrompt(s)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	c := a.runtimeConfig()
	c.Model = s.Model
	client, owner, before := *a.Client, a.conversation, a.Variables
	think, thinkingErr := a.Info.Think("off")
	if thinkingErr != nil {
		think, _ = a.Info.Think("low")
	}

	if err := (store.Store{Root: filepath.Join(a.Paths.Cache, "compaction")}).Save(s); err != nil {
		a.notice = "could not save recovery cache: " + err.Error()
		return nil
	}
	archive, err := a.Store.Archive(s)
	if err != nil {
		a.notice = "could not archive context: " + err.Error()
		return nil
	}

	timeout, _ := time.ParseDuration(c.Timeout)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	asked, answered := a.valuesAnswered()
	a.cancel = cancel
	a.busy = true
	a.compacting = true
	a.phase = "archiving context"
	go func() {
		defer cancel()

		values, e := answered(ctx)
		if e != nil {
			a.post(compactMsg{owner, s, archive, e})
			return
		}
		client.Variables = values
		prompt.Added += toldSize(values) - toldSize(before)
		result, e := contextual.Compact(ctx, &client, s, c, prompt, notes, values.Redact, think, func(phase string) { a.post(progressMsg{owner, phase}) })
		a.post(compactMsg{owner, result, archive, e})
	}()
	return tea.Batch(asked, a.next())
}

// toldSize is how many tokens it takes to tell the assistant of the private values.
func toldSize(values variables.Snapshot) int {
	told, _ := values.Instructions()
	return contextual.Estimate([]session.Message{{Content: told}})
}

// compactMode is always auto beside the screen, where nobody can be asked.
func (a *App) compactMode() string {
	if !a.onScreen() {
		return "auto"
	}
	return a.Config.Compact.Mode
}

// compactsUnasked reports whether a context with no room for what comes next is compacted without a question:
// where compaction is set to auto or nobody can be asked, and where the user left the turn to itself.
func (a *App) compactsUnasked() bool {
	return a.compactMode() == "auto" || a.unattended != nil && a.unattended()
}

// compactQuestion asks whether to compact: yes, yes with notes on what to keep, or no.
func (a *App) compactQuestion(owner, kind, title string, yes, no item, decline func() tea.Cmd) *question {
	q := &question{owner: owner, label: "compaction", decline: decline}
	q.open = func() tea.Cmd {
		a.popup = &menu{Kind: kind, Title: title, Asks: q, Items: []item{yes, {"notes · compact, and say what must be kept", "notes", ""}, no}}
		return nil
	}
	q.answer = func(m *menu, choice string) tea.Cmd {
		switch choice {
		case "yes":
			return a.startCompact()
		case "notes":
			a.openCompactNotes(m)
			return nil
		}
		return decline()
	}
	return q
}

// roomQuestion asks to compact before something the conversation has no room for.
func (a *App) roomQuestion(title string, yes, no item) *question {
	return a.compactQuestion("room", "overflow", title, yes, no, func() tea.Cmd {
		a.declineOverflow()
		a.popup = nil
		return nil
	})
}

// openCompactNotes opens a field for what the compaction must keep, over the question it answers.
func (a *App) openCompactNotes(over *menu) {
	a.popup = &menu{Kind: "compact-notes", Title: "what must the compaction keep?", Input: vim.New(), Asks: over.Asks, Back: over}
}

// compactNotesKey edits the notes. enter compacts with them, or without any when nothing was typed, and esc
// from normal mode returns to the question.
func (a *App) compactNotesKey(k tea.KeyMsg) tea.Cmd {
	m := a.popup
	if k.String() == "esc" && m.Input.Mode == "normal" {
		a.popup = m.Back
		return nil
	}
	if k.String() == "enter" || k.String() == a.Config.Keys["send"] {
		notes := m.Input.String()
		if utf8.RuneCountInString(strings.TrimSpace(notes)) > compactNotesLimit {
			a.notice = fmt.Sprintf("notes on what to keep take at most %d characters", compactNotesLimit)
			return nil
		}
		a.popup = nil
		return a.compactWith(notes)
	}

	m.Input.Key(k.String(), string(k.Runes))
	return nil
}

// failUnseen ends a background conversation whose queue would otherwise retry the failed step for ever.
func (a *App) failUnseen() {
	if !a.onScreen() {
		a.pause()
	}
}

// finishCompact saves accepted compacted context and resumes pending work when still applicable.
// the call compaction made room for is owed like any other, so it survives a start that fails. one that could not be
// sent for now is made again when something needs the room, and nothing that waits for it is given up.
func (a *App) finishCompact(m compactMsg) tea.Cmd {
	a.busy = false
	a.compacting = false
	a.cancel = nil
	if errors.Is(m.Err, provider.ErrWithheld) {
		if a.pendingAgent {
			a.owe()
		}
		a.pendingPrompt, a.pendingAgent = "", false
		a.refusesToSend()
		return a.reoffer()
	}
	if m.Err != nil {
		a.pendingPrompt = ""
		a.pendingAgent = false
		a.abandonCall()
		a.restoreQueued()
		a.notice = "compaction stopped: " + m.Err.Error()
		a.failUnseen()
		return a.reoffer()
	}

	m.Session.Draft, m.Session.Title, m.Session.Named = a.Session.Draft, a.Session.Title, a.Session.Named
	m.Session.FileHistory, m.Session.Agents, m.Session.Run = a.Session.FileHistory, a.Session.Agents, a.Session.Run
	m.Session.Archives = append(m.Session.Archives, m.Archive)
	a.hideMemory(&m.Session)
	if err := a.Store.Save(m.Session); err != nil {
		a.pendingPrompt = ""
		a.pendingAgent = false
		a.abandonCall()
		a.restoreQueued()
		a.notice = "could not commit compacted context: " + err.Error()
		a.failUnseen()
		return a.reoffer()
	}
	if a.onScreen() {
		a.remapConversation(a.Session.Messages, m.Session.Messages)
		a.thinkingExpanded = map[string]bool{}
	}
	a.Session = m.Session
	a.notice = "compacted · original context archived · pins and prior facts retained"

	if a.pendingPrompt != "" {
		pending := a.pendingPrompt
		a.pendingPrompt = ""
		if strings.TrimSpace(a.Prompt.String()) == pending {
			return a.submit()
		}
		a.notice += " · draft changed during compaction; review before sending"
	}

	if a.taken() != nil && a.proposal == nil {
		return a.runCall()
	}
	if a.pendingAgent {
		a.pendingAgent = false
		return a.continueEvidence()
	}

	if a.proposal != nil {
		return a.offer()
	}
	return nil
}

// hideMemory hides what became private while the memory of a compaction was written.
func (a *App) hideMemory(s *session.Session) {
	ids := s.RunIDs()
	s.Summary = contextual.RedactActions(s.Summary, a.Variables.Redact, ids)
	for i, fact := range s.Facts {
		s.Facts[i] = contextual.RedactActions(fact, a.Variables.Redact, ids)
	}
}

// declineOverflow keeps the context as it is: nothing pending is sent, and queued prompts return to the draft. a
// request that waits to be decided on stays, and so does any call when the room was for a prompt of the user's.
func (a *App) declineOverflow() {
	sending := a.pendingPrompt != ""
	a.pendingPrompt = ""
	a.pendingAgent = false
	if !sending && (a.proposal == nil || a.proposal.call == nil) {
		a.giveUpCall("the user declined to compact the full conversation", "you declined to compact the conversation")
	}
	a.restoreQueued()
}

// abandonCall ends the turn at a call that could not be given room. one that waits to be decided on needs no room
// yet and stays.
func (a *App) abandonCall() {
	call := a.taken()
	if a.proposal != nil && a.proposal.call != nil || call != nil && call.gating.fitted {
		return
	}
	a.agentStopped = true
	a.giveUpCall("compaction failed", "compaction failed")
}

// giveUpCall takes the current call out of the turn with everything it asks, and tells the model once what became
// of it and why.
func (a *App) giveUpCall(by, shown string) {
	if a.taken() == nil {
		return
	}
	end, _ := a.unfinished(by, shown)
	a.passCall()
	a.closeQuestion("room")
	a.unanswered(end.Content, end.Shown, a.notice)
}

// declineCompact persists a decline and starts compaction after the third refusal.
// an approval still pending is offered again and waits for quiet: another key may follow the one that answered.
func (a *App) declineCompact() tea.Cmd {
	a.popup = nil
	a.Session.Declines++
	a.persist(fmt.Sprintf("compaction declined %d/3", a.Session.Declines))

	if a.Session.Declines >= 3 {
		return a.startCompact()
	}
	if a.proposal != nil {
		return a.offer()
	}
	return a.runCall()
}
