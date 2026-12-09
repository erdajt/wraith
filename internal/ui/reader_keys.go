package ui

import tea "github.com/charmbracelet/bubbletea"

// readerKey routes output-viewer navigation, copying, refresh, cancellation and sharing.
func (a *App) readerKey(k tea.KeyMsg) tea.Cmd {
	m := a.popup
	if k.String() == a.Config.Keys["job_cancel"] {
		a.cancelJob(m.Record.ID)
		return nil
	}

	if k.String() == a.Config.Keys["output_share"] && (!m.Record.ShareOutput || m.Record.OutputHidden) {
		return a.shareRun(m.Record)
	}

	if k.String() == "r" && m.Reader.Buffer.Pending == "" && m.Reader.Buffer.Mode == "normal" {
		m.Reader.Frozen = false
		a.showRun(m.Record, m.Record.Output)
		return nil
	}

	// following and the editor have keys of their own, so every motion of the reader stays a motion.
	if k.String() == a.Config.Keys["output_follow"] {
		// the output is followed as it is written until a key moves the cursor again.
		if m.Reader.Follow = !m.Reader.Follow; m.Reader.Follow {
			m.Reader.Frozen = false
			a.showRun(m.Record, m.Record.Output)
			a.notice = "following the output"
		} else {
			a.notice = "the output stays where you read it"
		}
		return nil
	} else if k.String() == a.Config.Keys["output_editor"] {
		return a.edit("output", "", m.Reader.Buffer.String(), -1)
	}

	text, exit := m.Reader.key(k, min(a.height-8, 18)-3)
	if exit {
		a.popup = nil
	}
	if text != "" {
		return a.copyText(text, m.Reader.Buffer.Linewise)
	}
	return nil
}
