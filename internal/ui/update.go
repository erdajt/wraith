package ui

import (
	"fmt"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// update dispatches ui, provider and terminal events to their state handlers.
// a terminal that was cleared or resized is handed its pictures again.
// on a tick results are routed once, then every conversation takes its own next step.
func (a *App) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case editorResumeMsg:
		return a, a.resumeEditorTail(m)
	case emblemTick:
		return a, a.advanceEmblem(m)
	case historyReadyMsg:
		return a, a.finishHistory(m)
	case draftRefresh:
		return a, a.within(m.stream.owner, func() tea.Cmd { return a.refreshDrafts(m.stream) })
	case toolReplyMsg:
		var owner *conversation
		if m.call != nil {
			owner = m.call.owner
			if m.call.early {
				return a, nil
			}
		}
		return a, a.within(owner, func() tea.Cmd { return a.finishCall(m) })
	case packageReplyMsg:
		return a, m.answered(m.data, m.err)
	case pluginInvocationMsg:
		return a, a.callPluginInvocation(m)
	case pluginInvocationDiscardMsg:
		return a, a.discardPluginInvocation(m)
	case pluginInvocationResultMsg:
		cmd := a.applyPluginResult(m.Result)
		if m.Result.Runtime != a.plugins {
			return a, cmd
		}
		return a, tea.Batch(cmd, a.watchPluginInvocations(m.Result.Runtime))
	case workspaceQueryMsg:
		return a, a.deliverWorkspaceQuery(m)
	case judgeMsg:
		return a, a.within(m.owner, func() tea.Cmd { return a.finishJudge(m) })
	case titleMsg:
		return a, a.within(m.owner, func() tea.Cmd { return a.finishTitle(m) })
	case commandPolicyMsg:
		return a, a.within(m.owner, func() tea.Cmd { return a.finishCommandPolicy(m) })
	case pluginDecisionMsg:
		return a, a.submitPluginDecision(m)
	case pluginResourceMsg:
		return a, a.callPluginResource(m)
	case pluginResourceResultMsg:
		cmd := a.applyPluginResult(m.Result)
		if m.Result.Runtime != a.plugins {
			return a, cmd
		}
		return a, tea.Batch(cmd, a.watchPluginResources(m.Result.Runtime))
	case pluginChainEndedMsg:
		a.missedEdit(&m.last, a.notice)
		return a, a.runPluginSchedule(remainingPluginSchedules(m.last))
	case pluginScheduledMsg:
		return a, a.runPluginSchedule(m)
	case pluginNoticeMsg:
		return a, a.applyPluginNotice(m)
	case pluginReloadMsg:
		return a, a.finishPluginReload(m)
	case pluginResultMsg:
		return a, a.applyPluginResult(m)
	case queuedKeysMsg:
		return a, a.dispatchKeys(m)
	case keymapTimeoutMsg:
		return a, a.keymapTimeout(uint64(m))
	case tea.WindowSizeMsg:
		a.width = m.Width
		a.height = m.Height
		a.picturesSent = nil
	case tick:
		a.frame++
		a.sendPictures()
		a.drainJobs()
		a.unlend()
		if time.Since(a.jobsRead) >= time.Second {
			a.within(a.shown, func() tea.Cmd { a.refreshJobs(); return nil })
		}
		steps := []tea.Cmd{a.openHeld(false)}
		for _, c := range a.conversations() {
			steps = append(steps, a.within(c, a.advance))
		}
		for _, c := range a.background {
			a.within(c, a.settle)
		}
		jobs := tea.Batch(append(steps, a.lend(false))...)
		if a.Config.Animations {
			return a, tea.Batch(a.ticker(), jobs)
		}
		return a, tea.Batch(jobs, tea.Tick(time.Second, func(t time.Time) tea.Msg { return tick(t) }))
	case infoMsg:
		if m.Model == a.Session.Model && m.Serial == a.loadSerial {
			a.loading = false
			a.loadCancel = nil
			a.Info = m.Info
			a.connected = m.Err == nil
			switch retired := a.Config.Retired; {
			case m.Err != nil && retired != "":
				a.notice = retired + " · " + m.Err.Error()
			case m.Err != nil:
				a.notice = m.Err.Error()
			case retired != "":
				a.notice = retired
			default:
				a.notice = "model loaded · ready"
			}
			a.Config.Retired = ""
			if said := a.notice; a.refusesToSend() && m.Err != nil {
				a.notice += " · " + said
			}
			return a, a.resumeAfterLoad(m.Err == nil)
		}
	case copiedMsg:
		return a, a.finishClipboard(m)
	case tea.MouseMsg:
		return a, a.within(a.lent, func() tea.Cmd { return a.mouse(m) })
	case tea.KeyMsg:
		a.lastKey, a.retained = time.Now(), ""
		if c := a.lent; c != nil {
			said := c.notice
			cmd := a.within(c, func() tea.Cmd { return a.key(m) })
			if c.notice != said && c.notice != "" {
				a.notice = a.named(c) + " · " + c.notice
			}
			a.unlend()
			return a, cmd
		}
		return a, a.key(m)
	case pasteMsg:
		if m.ID = a.holder(m.ID, m.PTY); m.ID == "" {
			return a, a.drifted(m.PTY, nil, &m)
		}
		return a, a.pasted(m)
	case pasteTimeoutMsg:
		p := a.shells[a.holder(m.Shell, m.PTY)]
		if at := slices.IndexFunc(a.adrift, func(p *pane) bool { return p.PTY == m.PTY }); at >= 0 {
			p = a.adrift[at]
		}
		if p != nil && p.PTY == m.PTY && p.PasteID == m.ID {
			p.PTY.CancelPaste(p.PasteID)
			p.PasteCancelled = true
			a.notice = "shell did not acknowledge insertion · command retained; ctrl+c interrupts, restarting the shell resets it"
			if p.Paste != nil {
				a.notice = "the shell did not take the text · ctrl+c interrupts, restarting the shell resets it"
			}
		}
		return a, nil
	case terminalMsg:
		if m.ID = a.holder(m.ID, m.PTY); m.ID == "" {
			return a, a.drifted(m.PTY, &m, nil)
		}
		p := a.shells[m.ID]
		if !m.Open || m.Event.Err != nil {
			return a, a.terminalExited(m)
		}
		if reply := p.Screen.Feed(m.Event.Data); len(reply) > 0 {
			_ = p.PTY.Write(reply)
		}
		return a, a.readTerminal(m.ID)

	case streamMsg:
		return a, a.within(m.owner, func() tea.Cmd { return a.receive(m) })
	case progressMsg:
		return a, a.within(m.owner, func() tea.Cmd {
			a.phase = m.phase
			return a.next()
		})
	case compactMsg:
		return a, a.within(m.owner, func() tea.Cmd { return a.finishCompact(m) })
	case editedMsg:
		return a, a.receiveCapturedEdit(m, a.Config.Execution.FileHistoryBytes, a.Config.Execution.FileHistoryRecords)
	case packageEditMsg:
		return a, a.editForPackage(m.edit)
	case packageEditedMsg:
		return a, a.receivePackageEdit(m)
	case providerModelsMsg:
		a.providerModels(m)
	case signedInMsg:
		return a, a.signedIn(m)
	case signedOutMsg:
		a.signedOut(m)
	case modelsMsg:
		if m.Serial != a.catalogSerial || a.popup == nil || a.popup.Kind != "models-loading" {
			break
		}
		a.popup = nil
		if m.Err != nil {
			a.notice = m.Err.Error()
			break
		}

		a.popup = a.modelMenu("models", a.Config.Provider, m.Models)
		if len(m.Models) == 0 {
			a.notice = "no models found; configure a model catalog or choose a model id"
		}
	}
	return a, nil
}

// modelSize formats a known model size in decimal gigabytes, leaving unknown sizes blank.
func modelSize(size int64) string {
	if size == 0 {
		return ""
	}
	return fmt.Sprintf("%.1f gb", float64(size)/1e9)
}
