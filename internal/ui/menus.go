package ui

import (
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// menuKey routes popup input and dispatches the selected menu action.
func (a *App) menuKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	m := a.popup
	if m.Preview != nil {
		return a.previewKey(m, k)
	}
	if m.Reader != nil {
		return a.readerKey(k)
	}
	if m.Kind == "modify-command" {
		return a.modificationKey(k)
	}
	if m.Kind == "context-input" {
		return a.contextInput(k)
	}
	if m.Kind == "compact-notes" {
		return a.compactNotesKey(k)
	}
	if a.settingHelp(k) {
		return nil
	}
	if a.menuSearch(k) {
		return nil
	}

	if m.Kind == "pins" && !m.Searching {
		if cmd, ok := a.pinKey(k); ok {
			return cmd
		}
	}

	if m.Kind == "leader" && !m.Searching && m.Query == "" {
		if cmd, ok := a.leaderKey(k); ok {
			return cmd
		}
	}

	if m.Kind == "environment" && !m.Searching {
		if cmd, ok := a.environmentKey(k); ok {
			return cmd
		}
	}

	if (m.Kind == "jobs" || m.Kind == "history") && key == a.Config.Keys["job_cancel"] && m.Index >= 0 && m.Index < len(m.Items) {
		a.cancelJob(m.Items[m.Index].Value)
		return nil
	}

	if m.Kind == "jobs" && key == "x" && m.Index >= 0 && m.Index < len(m.Items) {
		a.cancelJob(m.Items[m.Index].Value)
		return nil
	}

	if m.Kind == "jobs" && key == "r" {
		a.refreshJobs()
		return nil
	}

	if m.Levels != nil && !m.Searching && slices.Contains([]string{"h", "left", "l", "right"}, key) {
		m.turnLevel(map[bool]int{true: -1, false: 1}[key == "h" || key == "left"])
		return nil
	}

	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		if len(m.Count) < 6 {
			m.Count += key
		}
		return nil
	}

	count, _ := strconv.Atoi(m.Count)
	count = max(1, count)
	m.Count = ""
	switch key {
	case "esc", "q":
		if m.Kind == "sessions" {
			a.resumePrompt = nil
		}
		if m.Kind == "setting-help" {
			a.popup = a.helpReturn
			a.helpReturn = nil
			return nil
		}
		if m.Kind == "command-preview" && a.proposal != nil {
			return a.approve(*a.proposal)
		}
		if m.Kind == "change" {
			a.declineChange()
			return nil
		}
		if m.Kind == "read" {
			a.declineRead()
			return nil
		}
		if r := a.wanted(); m.Kind == "read-preview" && r != nil {
			a.readDialog(r)
			return nil
		}
		if c := a.offered(); m.Kind == "change-preview" && c != nil {
			a.changeDialog(c)
			return nil
		}
		if m.Kind == "approval" || m.Kind == "command-policy" {
			a.declineCommand()
		}
		if m.Kind == "overflow" {
			a.declineOverflow()
		}
		if m.Kind == "compact" {
			return a.declineCompact()
		}
		a.popup = nil
		return nil
	case "j", "down":
		m.Index = min(len(m.Items)-1, m.Index+count)
	case "k", "up":
		m.Index = max(0, m.Index-count)
	case "g", "home":
		m.Index = 0
	case "G", "end":
		m.Index = max(0, len(m.Items)-1)
	case "ctrl+d", "pgdown":
		m.Index = min(len(m.Items)-1, m.Index+8*count)
	case "ctrl+u", "pgup":
		m.Index = max(0, m.Index-8*count)
	case "e":
		if m.Kind == "settings" {
			a.popup = nil
			return a.edit("config", "", "", -1)
		}
	case "y":
		if m.Kind == "compact" || m.Kind == "overflow" {
			a.popup = nil
			return a.startCompact()
		}
	case "n":
		if m.Kind == "compact" {
			return a.declineCompact()
		}

		if m.Kind == "overflow" {
			a.declineOverflow()
			a.popup = nil
			return nil
		}
	case "enter":
		if m.Index < 0 || m.Index >= len(m.Items) {
			a.popup = nil
			return nil
		}
		choice := m.Items[m.Index]
		if (a.admission != nil || a.historyWork != nil) && (m.Kind == "read" && (choice.Value == "allow" || choice.Value == "turn") || m.Kind == "change" && choice.Value == "apply" || m.Kind == "approval" && (choice.Value == "run" || choice.Value == "run-hidden")) {
			a.notice = "pending preparation holds this request · /retry or cancel to edit"
			return nil
		}
		a.popup = nil
		if choice.Value == "view" && slices.Contains([]string{"approval", "change", "read"}, m.Kind) || choice.Value == "edit" && m.Kind == "change" {
			a.popup = m
		}
		switch m.Kind {
		case "history-recovery", "capture-adoption", "restore-adoption":
			return a.chooseHistoryRecovery(m, choice.Value)
		case "fork":
			if choice.Value == "draft" {
				return a.forkPrompt(m.Fork, false)
			}
			if m.Fork != nil && slices.Contains([]string{"editor", "restore", "restore-editor"}, choice.Value) {
				request := *m.Fork
				request.editor = choice.Value != "restore"
				request.restore = choice.Value != "editor"
				return a.forkPrompt(&request, false)
			}
		case "fork-draft":
			if choice.Value == "replace" {
				return a.forkPrompt(m.Fork, true)
			}
			if choice.Value == "view" {
				if _, ok := a.forkTarget(m.Fork); ok {
					a.popup = m
					a.showPreview("fork-draft-preview", "current draft · :q returns to edit choices", m.Fork.draft)
				}
			}
		case "leader":
			return a.runCommand(choice.Value)
		case "environment":
			a.variableDetails(choice.Value)
		case "env-scope":
			return a.environmentCommand(choice.Value, false)
		case "env-global":
			pending := a.envPending
			a.envPending = ""
			if choice.Value == "continue" {
				return a.environmentCommand(pending, true)
			}
		case "history", "jobs":
			if agent := a.agentOf(choice.Value); agent != nil && m.Kind == "jobs" {
				return a.watch(agent.Session.ID)
			}
			record, err := a.jobRecord(choice.Value)
			if err != nil {
				a.notice = err.Error()
				return nil
			}
			a.showRun(record, record.Output)
		case "approval":
			if choice.Value == "edit" {
				a.popup = m
			}
			return a.approvalAction(choice.Value)
		case "change":
			return a.changeAction(choice.Value)
		case "read":
			return a.readAction(choice.Value)
		case "providers":
			return a.selectProvider(choice.Value)
		case "provider-models":
			return a.activateProvider(m.Prefix, choice.Value, m.level(choice.Value))
		case "models":
			return a.pickModel(choice.Value, m.level(choice.Value))
		case "theme":
			return a.set("theme", choice.Value)
		case "value":
			key, value, _ := strings.Cut(choice.Value, "=")
			return a.set(key, value)
		case "settings":
			return a.settingMenu(choice.Value)
		case "compact", "overflow":
			switch {
			case choice.Value == "yes":
				return a.startCompact()
			case choice.Value == "notes":
				a.openCompactNotes(m)
			case m.Kind == "compact":
				return a.declineCompact()
			default:
				a.declineOverflow()
			}
		case "sessions":
			return a.resume(choice.Value)
		case "archives":
			return a.restore(choice.Value)
		}
	}
	return nil
}
