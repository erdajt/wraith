package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// waited reports whether the assistant's turn waits for this request's result: every request of the assistant
// runs as a tracked job, and only one it asked to run in the background is not waited on.
func (p proposal) waited() bool { return p.launch.Agent && !p.launch.Detached }

// unasked reports whether the assistant's request runs without the user having decided on it.
func (p proposal) unasked() bool { return p.Continue && !p.asked }

type proposal struct {
	call                                    *pendingCall
	answers                                 session.Call // stays with the launch once its gate let go of call
	settle                                  func(decision, error) tea.Cmd
	Extension                               *extensionProposal
	Command, Language, Text, Source, Reason string
	Title                                   string
	Continue, Background, HideOutput        bool
	Notify                                  bool
	Resolved                                string
	launch                                  runner.Record
	timeout                                 time.Duration
	Variables                               variables.Snapshot
	prepared                                bool
	revising                                bool
	judged, asked                           bool
	concern                                 string
	policyEdited                            bool
	policyChanges                           []string
	policyRuntime                           *plugin.Runtime
	policyHooks                             [32]byte
	policyChecked                           bool
}

// history returns the command-history store within the application's data directory.
func (a *App) history() runner.History {
	return runner.History{Root: filepath.Join(a.Paths.Data, "commands")}
}

// approve prepares a command and opens its approval menu without executing it.
// while a turn runs it waits: a conversation has one approval, and the assistant's turn may need it next.
func (a *App) approve(p proposal) tea.Cmd {
	if p.Extension != nil {
		return a.showExtensionApproval(p)
	}
	if a.demo {
		a.notice = "commands do not run in demo mode"
		return nil
	}
	if a.busy && (a.onScreen() || a.conversation == a.root()) {
		return a.afterTurn("run", "your command", func() tea.Cmd { return a.approve(p) })
	}
	if a.busy {
		a.notice = "a command of yours shares the assistant's turn · run it once the response is finished, or /cancel first"
		return nil
	}

	if err := a.prepareProposal(&p); err != nil {
		a.notice = "command cannot run: " + err.Error()
		return nil
	}
	return a.checkCommandPolicy(p, "preview", false)
}

// showApproval presents the exact frozen launch tuple after policy validation.
func (a *App) showApproval(p proposal) tea.Cmd {
	p.asked = true
	a.proposal = &p
	a.popup = &menu{Kind: "approval", Title: a.asker("approve command · " + p.launch.Directory), Asks: a.commandQuestion("command approval", "", a.approveProposal), Items: []item{{"run", "run", "execute and save output"}, {"run · hide output from agent", "run-hidden", "execute without sharing output"}, {"edit", "edit", "save to execute once"}, {"view full command", "view", "scroll before deciding"}, {"ask assistant to modify", "modify", "describe the change"}, {"reject", "cancel", "do not execute"}}}
	if p.Background && !p.waited() {
		a.popup.Title = a.asker("approve background command · " + p.launch.Directory)
	}
	a.cautious()
	return nil
}

// runDirectory resolves the configured shell directory, falling back to the current directory.
func (a *App) runDirectory() string {
	dir := a.Config.Terminal.Directory
	if strings.HasPrefix(dir, "~/") {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, dir[2:])
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	return dir
}

// runApproved launches an approved proposal and records its receipt or opens its output view.
// a block run by hand has no dialog to return to, so one that cannot be prepared does not stay pending.
func (a *App) runApproved() tea.Cmd {
	if a.proposal == nil || a.admission != nil || a.busy || a.demo {
		return nil
	}
	if a.historyWork != nil {
		request := a.proposal
		return a.raise(a.commandQuestion("command approval", "", func() tea.Cmd {
			if a.proposal != request {
				return nil
			}
			return a.approveProposal()
		}))
	}

	p := *a.proposal
	if err := a.prepareProposal(&p); err != nil {
		a.notice = err.Error()
		if a.popup == nil && !p.Continue {
			a.proposal = nil
		}
		return nil
	}
	if p.launch.Session != a.Session.ID || p.launch.Generation != a.generation {
		a.notice = "command approval belongs to an earlier conversation or turn"
		a.proposal = nil
		return nil
	}
	if p.policyEdited {
		p.policyEdited = false
		return a.checkCommandPolicy(p, "preview", true)
	}
	return a.checkCommandPolicy(p, "execute", true)
}

// launchApproved starts a proposal only after the final policy check accepted its tuple.
func (a *App) launchApproved(p proposal) tea.Cmd {
	if a.admission != nil || a.historyWork != nil {
		return a.showApproval(p)
	}
	if p.settle != nil {
		return a.allow(p)
	}
	if p.Continue && p.launch.AgentRequested {
		if cmd, captured := a.startCapturedCommand(p, a.Config.Execution.FileHistoryBytes, a.Config.Execution.FileHistoryRecords); captured {
			return cmd
		}
	}

	a.proposal = nil
	record := p.launch
	record.Command, record.Source = p.Resolved, p.Source
	if p.HideOutput {
		record.OutputHidden, record.ShareOutput = true, false
	}

	a.jobs.SetLimit(a.Config.Execution.MaxJobs)
	if err := a.jobs.Start(context.Background(), record, p.timeout); err != nil {
		a.showApproval(p)
		a.notice = "command launch: " + a.Variables.Redact(err.Error())
		return nil
	}

	return a.acceptJob(record, p.unasked())
}

// shortID is the part of an id a job is shown and spoken of by; the whole id stays its key on disk.
func shortID(id string) string { return id[:min(len(id), 8)] }

// acceptJob records a successful launch and schedules agent evidence without blocking input. counts says that the
// job is a call of the assistant's nobody was asked about.
func (a *App) acceptJob(record runner.Record, counts bool) tea.Cmd {
	a.agentStopped = false
	if counts {
		a.toolCalls++
	}

	record.Status = "starting"
	a.activeRun = record

	if record.Background {
		a.popup = nil
		a.notice = "background job " + shortID(record.ID) + " · /jobs shows live output"

		if record.Notify {
			a.notice += " · notifies the assistant when finished"
		} else if record.Agent && !record.Detached {
			a.awaited[record.ID] = time.Now()
			a.notice = "command running · " + shortID(record.ID) + " · /jobs shows live output"
		} else if record.Agent {
			a.awaited[record.ID] = time.Time{}
			return a.receiptJob(record)
		}
		return nil
	}

	a.cancel = func() { a.jobs.Stop(record.ID, "user") }
	a.busy, a.executing = true, true
	a.phase = "running command"
	a.showRun(record, "")
	return nil
}

// receiptJob tells the model a job runs in the background and lets the live turn continue without it.
// a receipt that could not be saved stays due and is tried again after a pause.
func (a *App) receiptJob(record runner.Record) tea.Cmd {
	candidate := a.Session.Clone()
	candidate.Answer(askedBy(record), a.receipt(record))
	if err := a.Store.Save(candidate); err != nil {
		a.notice = "the command runs, but the conversation could not be saved · trying again in ten seconds · " + err.Error()
		a.pause()
		return nil
	}
	a.Session = candidate
	delete(a.awaited, record.ID)

	if record.Generation != a.generation || a.agentStopped {
		return nil
	}
	if a.canContinue() {
		return a.continueEvidence()
	}
	a.owe()
	return nil
}

// detachAwaited moves a command the agent turn has waited on for too long to the background.
// a turn that is older or stopped gets no receipt for a command it still waited on, only the result when it ends.
// a command already given to the background keeps its receipt due.
func (a *App) detachAwaited() tea.Cmd {
	if len(a.awaited) == 0 || !a.canAppend() || a.paused() {
		return nil
	}
	wait, _ := time.ParseDuration(a.Config.Execution.ForegroundWait)
	for _, job := range a.jobs.Snapshot() {
		r := job.Record
		since, waiting := a.awaited[r.ID]
		if !waiting || !r.Finished.IsZero() || time.Since(since) < wait {
			continue
		}
		if r.Session != a.Session.ID {
			if a.conversationOf(r.Session) == nil && a.waitsOn(r.ID) {
				delete(a.awaited, r.ID)
			}
			continue
		}
		if a.waitsOn(r.ID) && (r.Generation != a.generation || a.agentStopped) {
			delete(a.awaited, r.ID)
			continue
		}
		return a.receiptJob(r)
	}
	return nil
}

// waitedHere reports whether the turn of the conversation on screen is waiting on a command that still runs.
func (a *App) waitedHere() bool {
	if a.jobs == nil || len(a.awaited) == 0 {
		return false
	}
	return slices.ContainsFunc(a.jobs.Snapshot(), func(job runner.Job) bool {
		return a.waitsOn(job.Record.ID) && job.Record.Finished.IsZero() && job.Record.Session == a.Session.ID
	})
}

// waitsOn reports whether a turn still waits on a job. one handed to the background is not waited
// on any more, even while its receipt has yet to be written.
func (a *App) waitsOn(id string) bool {
	since, waiting := a.awaited[id]
	return waiting && !since.IsZero()
}

// backgroundWaited hands the command this conversation's turn is waiting on to the background now, as the
// foreground wait does once it runs out: the assistant gets the receipt and carries on with other work.
// a receipt that is still due from an earlier move is tried again at once.
func (a *App) backgroundWaited() tea.Cmd {
	moved := false
	if a.jobs != nil {
		for _, job := range a.jobs.Snapshot() {
			if _, due := a.awaited[job.Record.ID]; due && job.Record.Finished.IsZero() && job.Record.Session == a.Session.ID {
				a.awaited[job.Record.ID] = time.Time{}
				moved = true
			}
		}
	}
	if !moved {
		a.notice = "the assistant is not waiting on a command"
		return nil
	}

	a.owedAfter = time.Time{}
	cmd := a.detachAwaited()
	if !a.paused() {
		a.notice = "moved to the background · the assistant is told when it finishes"
	}
	return cmd
}

// receipt builds the notice that tells the model a job continues without its turn.
func (a *App) receipt(record runner.Record) session.Message {
	status := "running"
	if record.Detached {
		status = ""
	}
	return session.Evidence{ID: record.ID, Kind: "started", Status: status, Title: record.Title, Command: a.Variables.Redact(record.Command), Tool: toolName(record), Hidden: record.OutputHidden || !record.ShareOutput, File: a.outputFile(record)}.Message()
}

// outputFile returns the path of a job's raw output file when the model may be told about it.
// hidden output is never advertised, and neither is a file the filesystem could not provide.
func (a *App) outputFile(record runner.Record) string {
	if record.OutputHidden || !record.ShareOutput {
		return ""
	}
	path := a.history().OutputPath(record.ID)
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// releaseAwaited adds a receipt for every command the current turn still waits on, because a new prompt ends that wait.
// it returns the released ids so the caller forgets them only once the prompt is saved.
func (a *App) releaseAwaited(candidate *session.Session) []string {
	if len(a.awaited) == 0 {
		return nil
	}
	var released []string
	records := make([]runner.Record, 0, len(a.awaited))
	for _, job := range a.jobs.Snapshot() {
		if _, waiting := a.awaited[job.Record.ID]; waiting && job.Record.Finished.IsZero() && job.Record.Session == candidate.ID {
			records = append(records, job.Record)
		}
	}
	slices.SortFunc(records, func(a, b runner.Record) int { return a.Started.Compare(b.Started) })
	for _, r := range records {
		candidate.Answer(askedBy(r), a.receipt(r))
		released = append(released, r.ID)
	}
	return released
}

// syncJobs routes job updates and takes the current conversation's next step.
func (a *App) syncJobs() tea.Cmd {
	a.drainJobs()
	return a.advance()
}

// drainJobs applies job updates once for the whole workspace: finished jobs are kept by id until
// the conversation that owns them stores their notice, whichever conversation that is.
// a job whose record could not be saved stays with the manager and is still delivered, once.
func (a *App) drainJobs() {
	if a.jobs == nil {
		return
	}

	select {
	case <-a.jobs.Updates:
		for _, job := range a.jobs.Snapshot() {
			r := job.Record
			if viewer := a.shown.popup; viewer != nil && viewer.Kind == "run-output" && viewer.Record.ID == r.ID {
				a.within(a.shown, func() tea.Cmd {
					a.showRun(r, r.Output)
					return nil
				})
			}

			for _, c := range a.conversations() {
				if r.ID != c.activeRun.ID {
					continue
				}
				c.activeRun = r
				if c.executing && !r.Finished.IsZero() {
					c.busy, c.executing, c.cancel = false, false, nil
					c.notice = fmt.Sprintf("command %s · exit %d · /history", r.Status, r.ExitCode)
				}
			}

			if !r.Finished.IsZero() {
				if a.capturedJobs[r.ID] != nil {
					continue
				}
				delete(a.awaited, r.ID)
				if job.Err != nil {
					if a.unsaved[r.ID] {
						continue
					}
					a.unsaved[r.ID] = true
					a.shown.notice = "command history: " + job.Err.Error()
				}
				a.pendingRuns[r.ID] = r
				a.jobs.Forget(r.ID)
			}
		}
	default:
	}
}

// advance takes the current conversation's next step: a receipt for a command that outlived its wait,
// the reply to a tool request, queued prompts, then the notices and model call it is owed.
func (a *App) advance() tea.Cmd {
	cmd := a.advanceHistory()
	if a.historyWork != nil {
		return cmd
	}
	return tea.Batch(cmd, a.advanceConversation())
}

func (a *App) advanceConversation() tea.Cmd {
	if a.jobs == nil {
		return nil
	}
	if a.admission != nil {
		return a.readPromptHistory()
	}
	if cmd := a.detachAwaited(); cmd != nil {
		return cmd
	}
	if a.taken() != nil {
		if !a.paused() {
			a.storeRuns()
		}
		return a.runCall()
	}
	if cmd := a.sendQueued(); cmd != nil {
		return cmd
	}
	return a.deliverRuns()
}

// storeRuns saves pending completion notices as soon as nothing else is running, and records the model call they owe.
// storing never waits for a draft, a shell pane or a tool reply that is itself held back; it reports false when the save failed.
func (a *App) storeRuns() bool {
	if a.historyWork != nil || !a.canAppend() {
		return true
	}
	candidate, wake, notified := a.pendingEvidence()
	if len(candidate.DeliveredRuns) == len(a.Session.DeliveredRuns) {
		return true
	}
	if err := a.Store.Save(candidate); err != nil {
		a.notice = "command evidence pending: " + err.Error()
		a.pause()
		return false
	}
	a.Session = candidate
	for _, id := range candidate.DeliveredRuns {
		delete(a.pendingRuns, id)
		delete(a.recoveredRuns, id)
		delete(a.wrote, id)
	}
	if wake {
		a.owe()
	}
	if notified {
		a.toolCalls = 0
	}
	return true
}

// pause rests this conversation's loop after a step that could not be taken,
// so it is tried again in ten seconds or when the configuration changes, never on every tick.
func (a *App) pause() {
	a.owedAfter, a.owedConfig = time.Now().Add(10*time.Second), configDigest(a.Config)
}

// paused reports whether the loop is resting after a failed step.
func (a *App) paused() bool {
	return time.Now().Before(a.owedAfter) && a.owedConfig == configDigest(a.Config)
}

// owe records that the current turn of this conversation is owed a model call.
func (a *App) owe() {
	if a.receiptSession != a.Session.ID || a.receiptGeneration != a.generation {
		a.owedAfter = time.Time{}
	}
	a.receiptSession, a.receiptGeneration = a.Session.ID, a.generation
}

// owed reports whether the live turn is still owed a model call.
func (c *conversation) owed() bool {
	return c.receiptSession == c.Session.ID && c.receiptGeneration == c.generation && !c.agentStopped
}

// deliverRuns stores pending completion notices, then starts the model call they owe once input is free.
// the owed call stays owed until it starts or its turn ends; a call that could not start is retried
// when the configuration changes or after a pause, never on every tick.
func (a *App) deliverRuns() tea.Cmd {
	cmd := a.advanceHistory()
	if a.historyWork != nil {
		return cmd
	}
	if !a.owed() {
		a.receiptSession, a.receiptGeneration = "", ""
	}
	if a.paused() || !a.storeRuns() || a.receiptSession == "" || !a.canContinue() {
		return cmd
	}
	return tea.Batch(cmd, a.continueEvidence())
}

// showRun refreshes the output viewer while preserving frozen text during navigation.
func (a *App) showRun(r runner.Record, output string) {
	previous := a.popup
	if previous != nil && previous.Reader != nil && previous.Record.ID == r.ID && previous.Reader.Frozen {
		previous.Record = r
		return
	}

	note := ""
	if r.Finished.IsZero() && r.TailOffset > 0 {
		output = r.Tail
		note = fmt.Sprintf("[live tail from byte %d; captured prefix is retained in history]\n", r.TailOffset)
	}

	text := fmt.Sprintf("$ %s\n\ndirectory: %s\nstatus: %s · exit: %d\n%s\n\n%s%s", r.Command, r.Directory, r.Status, r.ExitCode, r.Error, note, output)
	if r.Truncated && !r.Finished.IsZero() {
		text += fmt.Sprintf("\n[retained prefix ends at byte %d; recent tail starts at byte %d]\n%s", len(r.Output), r.TailOffset, r.Tail)
	}
	text = clean(text)
	a.popup = &menu{Kind: "run-output", Title: "command output", Record: r}
	if previous != nil && previous.Reader != nil && previous.Record.ID == r.ID {
		a.popup.Reader = previous.Reader
		a.popup.Reader.Buffer.Text = []rune(text)
	} else {
		a.popup.Reader = newReader(text)
	}
	if reader := a.popup.Reader; reader.Follow {
		reader.Buffer.Pos = max(0, len(reader.Buffer.Text)-1)
	}
}

// showText opens sanitized, wrapped text in a scrollable menu.
func (a *App) showText(kind, title, text string) {
	var items []item
	for _, line := range strings.Split(ansi.Hardwrap(clean(text), max(20, min(a.width-12, 84)), true), "\n") {
		items = append(items, item{Label: line})
	}
	a.popup = &menu{Kind: kind, Title: title, Items: items}
}

// openHistory lists approved commands with their saved status and exit codes.
func (a *App) openHistory() tea.Cmd {
	records, err := a.jobList()
	if err != nil {
		a.notice = err.Error()
		return nil
	}

	items := []item{}
	for _, r := range records {
		items = append(items, item{Label: r.Command, Value: r.ID, Detail: fmt.Sprintf("%s · %s · exit %d", strings.ToLower(r.Started.Local().Format("Jan 02 15:04")), r.Status, r.ExitCode)})
	}
	a.popup = &menu{Kind: "history", Title: "approved commands", Hints: "enter opens saved output", Items: items}
	return nil
}

// prepareProposal freezes variable expansion, execution settings and turn identity for an approval. the private
// values of a call were read when it was prepared for its gates.
func (a *App) prepareProposal(p *proposal) error {
	if p.prepared {
		return nil
	}

	if p.call == nil {
		if err := a.refreshVariables(); err != nil {
			return err
		}
	}

	command, err := a.Variables.Shell(p.Command)
	if err != nil {
		return err
	}
	p.Resolved, p.Variables = command, a.Variables
	agent := a.protocol() == "agent"
	detached := agent && p.Background || p.Notify
	p.Background = p.Background || agent || p.Notify

	if a.generation == "" {
		a.generation = session.ID()
	}

	p.timeout, err = time.ParseDuration(a.Config.Execution.CommandTimeout)
	if err != nil {
		return err
	}

	p.launch = runner.Record{
		ID: session.ID(), Session: a.Session.ID, Command: command,
		Directory: resolved(a.runDirectory()), Shell: a.Config.Shell[0], Source: p.Source,
		Environment: append(os.Environ(), a.Variables.Environment()...),
		Agent:       agent, ShareOutput: agent || a.Config.Execution.Shares(),
		Background: p.Background, Detached: detached, Notify: p.Notify, CaptureLimit: a.Config.Execution.CaptureBytes, TailLimit: a.Config.Execution.TailBytes,
	}
	p.launch.Generation, p.launch.Title = a.generation, p.Title
	p.launch.AgentRequested = p.Continue
	p.launch.CallID, p.launch.CallName = p.answers.ID, p.answers.Name
	p.prepared = true
	return nil
}

// askedBy is the call of the assistant that a job was started for, if there was one.
func askedBy(r runner.Record) session.Call { return session.Call{ID: r.CallID, Name: r.CallName} }

// receipted reports whether the conversation already holds a background receipt for a job.
func receipted(messages []session.Message, id string) bool {
	for _, message := range messages {
		if evidence := message.Evidence; evidence != nil && evidence.ID == id && evidence.Kind == "started" {
			return true
		}
	}
	return false
}

// canContinue reports whether a model call may start: nothing else runs and the assistant is not waiting to ask something.
// a draft or a focused shell pane does not hold a call back, because a call leaves both untouched
// and anything it needs to ask waits for free input.
func (a *App) canContinue() bool {
	return !a.queuedDraft && !a.unsavedDecision() && a.canAppend() && a.held == nil
}

// canAppend reports whether a notice can join the conversation without disturbing an operation, a selection or a popup.
// a draft or a focused shell pane does not hold a notice back, because appending leaves both untouched.
// loading, the editor and a selection belong to the conversation on screen, so they hold back only that one.
func (a *App) canAppend() bool {
	return a.admission == nil && a.appendReady()
}

// appendReady checks the existing conversation and input holds independently of prompt preparation.
func (a *App) appendReady() bool {
	if a.busy {
		return false
	}
	if a.onScreen() && (a.loading || a.editing || a.visualMode != "") {
		return false
	}
	return a.popup == nil || a.popup.Kind == "run-output" && (a.popup.Reader == nil || !a.popup.Reader.Frozen)
}

// pendingEvidence assembles undelivered results for the current session. wake reports whether the model is owed
// a call; notified that a background completion asks for it, which starts a model turn of its own. a model that
// continued past a job gets the outcome, reads output only if it needs it, and is woken whichever turn started it.
func (a *App) pendingEvidence() (candidate session.Session, wake, notified bool) {
	candidate = a.Session.Clone()
	records := make([]runner.Record, 0, len(a.pendingRuns))
	for _, r := range a.pendingRuns {
		records = append(records, r)
	}
	slices.SortFunc(records, func(a, b runner.Record) int { return a.Started.Compare(b.Started) })

	for _, r := range records {
		id := r.ID
		if r.Session != candidate.ID {
			continue
		}
		if slices.Contains(candidate.DeliveredRuns, id) {
			delete(a.pendingRuns, id)
			delete(a.recoveredRuns, id)
			delete(a.wrote, id)
			continue
		}
		if !a.recoveredRunReady(id) {
			continue
		}
		candidate.DeliveredRuns = append(candidate.DeliveredRuns, id)
		report := r.Agent || r.ShareOutput && !r.OutputHidden
		if !slices.Contains(candidate.SharedRuns, id) && (report || r.Notify) {
			background := receipted(candidate.Messages, id)
			evidence := a.finishedEvidence(r)
			if !background || r.Delegated {
				evidence = a.commandEvidence(r)
			}
			candidate.Answer(askedBy(r), evidence.Message())
			if report {
				for _, row := range a.writeRows(id) {
					candidate.Share(row)
				}
			}
			if r.ShareOutput && !r.OutputHidden {
				candidate.SharedRuns = append(candidate.SharedRuns, id)
			}
			live := !a.agentStopped && r.Status != "cancelled"
			wake = wake || live && (r.Notify || background || r.Generation == a.generation)
			notified = notified || live && (r.Notify || background)
		} else if r.CallID != "" && !report && !slices.Contains(candidate.SharedRuns, id) {
			candidate.Answer(askedBy(r), session.Message{Role: "notice", Content: "the user approved the command and has not shared what came of it.", Shown: "what came of the command is not shared with the assistant"})
		}
	}

	return candidate, wake, notified
}
