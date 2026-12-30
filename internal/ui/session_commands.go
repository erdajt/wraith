package ui

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/session"
)

// sessionCommand handles session navigation, export, retry and terminal restart commands.
// retry is the user's word to go on, so the turn gets its full allowance again. while file history has to be settled
// it does that first, and leaves a reply that is being written alone.
func (a *App) sessionCommand(name, arg string) tea.Cmd {
	switch name {
	case "clear", "retry":
		if a.busy && a.onScreen() && (name == "clear" || a.unresolved() == "") {
			said := map[string]string{"clear": "a new chat", "retry": "asking again"}[name]
			return a.afterStop(name, said, func() tea.Cmd { return a.sessionCommand(name, arg) })
		}
	}
	switch name {
	case "clear":
		if a.promptWaits() {
			return nil
		}
		if err := a.Store.Save(a.Session); err != nil {
			a.notice = err.Error()
			return nil
		}
		a.decision = nil

		s := session.New(a.Config.Model)
		s.Directory = a.Directory
		s.Provider = a.Config.Provider
		if err := a.Store.Save(s); err != nil {
			a.notice = err.Error()
			return nil
		}
		a.discardEditor()
		a.drafts, a.inspection = nil, nil
		a.cancelAdmission()
		a.Session = s
		a.toolCalls, a.refused = 0, 0
		a.generation, a.agentStopped = "", true
		a.dropCalls()
		a.dropHeld()
		a.thinkingExpanded = map[string]bool{}
		a.resetChatNavigation()
		a.selected = 0
		a.offset = 0
		a.follow = true
		a.resetPrompt("")
		a.pendingPrompt = ""
		a.notice = "new chat · persistent instructions retained"
		return a.probe()
	case "resume":
		if arg != "" {
			return a.resume(arg)
		}
		if a.home != nil {
			return a.watch("")
		}

		list, err := a.Store.ListDirectory(a.Directory)
		if err != nil && len(list) == 0 {
			a.notice = err.Error()
			return nil
		}

		items := []item{}
		for _, s := range list {
			if !s.Empty() {
				items = append(items, item{s.Title, s.ID, strings.ToLower(s.Updated.Local().Format("Jan 02 15:04")) + " · " + s.ID[:8]})
			}
		}
		a.popup = &menu{Kind: "sessions", Title: "saved chats", Items: items}
		if err != nil {
			a.popup.Hints = "unreadable session files skipped · check the status message"
			a.notice = err.Error()
		}
	case "archives":
		paths, err := filepath.Glob(filepath.Join(a.Paths.Data, "archives", a.Session.ID+"-*.json.gz"))
		if err != nil {
			a.notice = err.Error()
			return nil
		}

		items := []item{}
		for _, p := range paths {
			info, err := os.Stat(p)
			if err != nil {
				continue
			}
			items = append(items, item{strings.ToLower(info.ModTime().Local().Format("Jan 02 15:04:05")), filepath.Base(p), filepath.Base(p)})
		}
		a.popup = &menu{Kind: "archives", Title: "archives", Hints: "enter forks the original into a new chat", Items: items}
	case "restore":
		return a.restore(arg)
	case "export":
		if arg == "" {
			arg = filepath.Join(a.Paths.Data, "exports", a.Session.ID+"-"+time.Now().Format("20060102-150405")+".md")
		}
		if strings.HasPrefix(arg, "~/") {
			home, _ := os.UserHomeDir()
			arg = filepath.Join(home, arg[2:])
		}

		if err := a.refreshVariables(); err != nil {
			a.notice = err.Error()
			return nil
		}
		b := a.Variables.Redact(Export(a.Session))
		if err := fsutil.Bytes(arg, []byte(b)); err != nil {
			a.notice = err.Error()
		} else {
			a.notice = "exported " + arg
		}
	case "retry":
		if operation := a.historyWork; operation != nil {
			if operation.intent != nil || operation.readiness != nil || operation.sharing != nil {
				if a.admission != nil {
					a.admission.failed = false
				}
				if a.readinessCurrent(a.readiness) && a.readiness.failed {
					a.readiness = nil
				}
				return nil
			}
			if operation.phase != nil {
				a.notice = "files are still being saved or put back · nothing to retry yet"
				return nil
			}
			switch {
			case operation.file != nil:
				return a.retryCapturedChange()
			case operation.command != nil:
				return a.retryCapturedCommand()
			case operation.undo != nil:
				return a.retryHistoryUndo()
			case operation.recovery != nil:
				return a.retryHistoryRecovery()
			}
			return nil
		}
		if a.sharing != nil && a.sharing.failed {
			return a.readSharedHistory(a.sharing)
		}
		if a.admission != nil {
			if !a.admission.failed {
				a.notice = "the prompt is still being prepared"
			}
			a.admission.failed = false
			return a.advancePrompt()
		}
		if a.readinessCurrent(a.readiness) && a.readiness.failed {
			a.readiness = nil
			return a.advanceHistory()
		}
		if !a.saveDecision() || a.refusesToSend() {
			return nil
		}
		if n := len(a.Session.Messages); n > 0 && a.Session.Messages[n-1].Interrupted {
			a.Session.Messages = a.Session.Messages[:n-1]
		}
		if n := len(a.Session.Messages); n == 0 || a.Session.Messages[n-1].Speaker() != "user" {
			a.notice = "no interrupted request to retry"
			return nil
		}
		a.discardEditor()
		a.endDrafts("cancelled", a.partial.Content)
		a.agentStopped, a.toolCalls, a.refused, a.notice = false, 0, 0, ""
		return a.continueEvidence()
	case "quit", "q":
		return a.quit()
	}
	return nil
}
