package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

type draftDecision struct {
	reason   string
	recorded bool
	revising bool
}

type previewAction struct {
	ref                  draftRef
	reason               string
	width, height, start int
	end                  int
}

// decidingDraft checks the exact source still owned by the unfinished response.
func (a *App) decidingDraft(ref draftRef) bool {
	d := a.drafts
	return a.onScreen() && a.busy && !a.compacting && !a.executing && !a.ended && !a.streamStopped &&
		d != nil && d.owner == a.conversation && d.serial == a.streamSerial && d.status == "" && d.source(ref) != nil
}

func (a *App) decideDraft(m *menu, ref draftRef, reason string) tea.Cmd {
	if m == nil || a.inspection != m || m.Preview.draft != ref || !a.decidingDraft(ref) {
		a.notice = "this preview no longer belongs to a generating request"
		return nil
	}
	a.stopAgent("decline")
	a.restoreQueued()
	a.decision = &draftDecision{reason: reason, revising: reason == "revise"}
	a.inspection, a.keyPending = nil, nil
	a.focus = "prompt"
	a.notice = "response rejected · stopping generation"
	if a.decision.revising {
		a.Prompt.Mode = "insert"
		a.notice = "stopping generation · describe the change and send your prompt"
	}
	if a.cancel != nil {
		a.cancel()
	}
	return nil
}

// unsavedDecision holds continuation until an explicit action can save the decision.
func (a *App) unsavedDecision() bool {
	return a.decision != nil && a.decision.recorded
}

func (a *App) saveDecision() bool {
	if !a.unsavedDecision() {
		return true
	}
	if err := a.Store.Save(a.Session); err != nil {
		a.notice = "save failed: " + err.Error() + " · send a prompt or /retry to save and continue"
		return false
	}
	a.decision = nil
	return true
}

func (d *draftDecision) message() session.Message {
	if d.reason == "revise" {
		return session.Message{Role: "notice", Content: "the user asked for a different response before generation finished. none of its unfinished requests were executed. wait for the user's next instructions and use them to revise your response.", Shown: "change requested before generation finished · unfinished requests were not executed"}
	}
	return session.Message{Role: "notice", Content: "the user rejected your response while it was being generated. none of its unfinished requests were executed. wait for the user's next instructions.", Shown: "response rejected before generation finished · unfinished requests were not executed"}
}

// previewDecisionKey preserves plain text inside searches, commands and pending motions.
func (a *App) previewDecisionKey(p *preview, k tea.KeyMsg) bool {
	b := p.readers[p.active].Buffer
	idle := !p.commandMode && b.Mode != "search" && b.Pending == "" && b.Count == "" && b.OperatorCount == ""
	return idle || k.Alt || strings.HasPrefix(k.String(), "ctrl+") || k.Type <= tea.KeyF1 && k.Type >= tea.KeyF20
}

// draftFooter caches only a complete, visible action against its rendered source and geometry.
func (a *App) draftFooter(p *preview, status string) string {
	p.actions = [2]previewAction{}
	if a.height < 4 || !a.decidingDraft(p.draft) {
		return status
	}
	footer := ""
	for i, action := range []struct{ reason, label string }{{"reject", "reject"}, {"revise", "request change"}} {
		label := action.label
		if a.Config.Tips {
			label += " (" + a.Config.Keys["preview_"+action.reason] + ")"
		}
		label = strings.ReplaceAll(clean(label), "\n", " ")
		start, end := ansi.StringWidth(footer), ansi.StringWidth(footer)+ansi.StringWidth(label)
		if end > a.width {
			continue
		}
		p.actions[i] = previewAction{ref: p.draft, reason: action.reason, width: a.width, height: a.height, start: start, end: end}
		footer += label + " · "
	}
	return footer + status
}
