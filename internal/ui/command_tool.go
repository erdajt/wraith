package ui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
)

const (
	commandsText = `Commands:
When a task needs a shell command, request it with request_command and say first what it does; do not stop at a command the user would have to run. Never state what a command shows before you are given its result. To show one without running it, use an sh fence.
` + freshShell + `
A command is waited for and its result arrives by itself. For long work set background: a receipt with the job id arrives at once, and a notification reports the end with the last lines of output. It may name a file with the raw output; use that path only inside a requested command. With notify you are told only when it ends, without a receipt. Never poll for an end, never use shell '&', never invent a job id.
A result gives short output whole and long output as its first and last lines, and names the lines it leaves out. Output the user hides never reaches you.`

	suggestionsText = `Commands:
Put the commands you suggest in sh fences: the user inspects, edits and runs them. Only for one concrete step you want run now, use request_command; it waits in the conversation until the user opens it.
` + freshShell + `
Output stays private unless the user shares it or has automatic sharing on. Do not assume that a command succeeded, do not guess hidden output, and do not go on alone: wait for the user, for shared results, or for the notice you asked for with notify. A command with background alone brings no notice.`

	freshShell = `Each command runs in a fresh shell in the working directory; cd and environment changes do not carry over. No interactive programs or privilege prompts.`
)

// commandsSection tells the assistant how it takes part in running commands, and what bounds one.
func (a *App) commandsSection() string {
	if _, offered := a.tools[contextual.CommandTool]; !offered {
		return ""
	}
	if a.protocol() == "blocks" {
		return suggestionsText
	}
	e := a.Config.Execution
	return commandsText + fmt.Sprintf("\nA waited command moves to the background after %s; every command is stopped after %s. At most %d commands run at once.", e.ForegroundWait, e.CommandTimeout, e.MaxJobs)
}

// commandTool runs the shell commands the assistant asks for. a compaction that is due comes before the question
// about one, since its output has to fit.
func (a *App) commandTool() tool {
	return tool{offer: contextual.CommandOffer(), label: "requested command", prepare: prepareCommand, propose: proposeCommand, ask: a.settleContext, start: a.startCommand}
}

// prepareCommand checks a request. its private values stay references until it is put to whoever decides.
func prepareCommand(call *pendingCall, p *preparedCall) error {
	p.directory = resolved(p.directory)
	_, err := contextual.Command(call.Call)
	return err
}

// proposeCommand is the command a call asks for.
func proposeCommand(call *pendingCall) (*proposal, error) {
	request, err := contextual.Command(call.Call)
	if err != nil {
		return nil, err
	}
	if call.changed() != "" {
		request.Title = ""
	}
	return &proposal{answers: call.Call, changed: call.changed(), decided: call.gating.asked, Command: request.Command, Reason: request.Reason, Title: request.Title, Text: request.Command, Language: "sh", Source: "model", Continue: true, settings: &call.prepared.runSettings, Background: request.Background, Notify: request.Notify}, nil
}

// startCommand launches a command. one nobody was asked about meets the policy first.
func (a *App) startCommand(p *proposal, asked bool) tea.Cmd {
	if !asked {
		a.proposal = p
		return a.runUnasked()
	}
	return a.launchApproved(*p)
}
