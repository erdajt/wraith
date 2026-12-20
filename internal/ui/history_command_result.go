package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
)

// startCapturedJob takes a finished manager record without releasing its delivery ownership.
func (a *App) startCapturedJob() tea.Cmd {
	if a.historyWork != nil || a.jobs == nil {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	var selected *runner.Job
	for _, job := range a.jobs.Snapshot() {
		if a.capturedJobs[job.Record.ID] == nil || job.Record.Finished.IsZero() {
			continue
		}
		if selected == nil || job.Record.Started.Before(selected.Record.Started) || job.Record.Started.Equal(selected.Record.Started) && job.Record.ID < selected.Record.ID {
			selected = &job
		}
	}
	if selected == nil {
		return nil
	}

	receipt := a.capturedJobs[selected.Record.ID]
	operation := &historyOperation{owner: receipt.owner, root: receipt.identity.root, storage: receipt.storage, command: &commandCaptureWork{identity: receipt.identity, job: selected, receipt: receipt}}
	a.historyWork = operation
	return a.dispatchCapturedCommand(operation, "observe", nil)
}

// publishCapturedJob releases delivery only after the original terminal outcomes are durable.
func (a *App) publishCapturedJob(operation *historyOperation) tea.Cmd {
	work := operation.command
	job, observation := work.job, work.observation
	record := job.Record
	if a.capturedJobs[record.ID] != work.receipt {
		return nil
	}
	if job.Err != nil {
		a.unsaved[record.ID] = true
		a.noticeCapturedCommand(operation, "command history: "+job.Err.Error())
	}
	if observation.err != nil {
		a.noticeCapturedCommand(operation, "command file observation: "+observation.err.Error())
	}

	delete(a.awaited, record.ID)
	delete(a.recoveredRuns, record.ID)
	a.pendingRuns[record.ID] = record
	if record.ShareOutput && !record.OutputHidden && len(observation.writes) > 0 {
		a.wrote[record.ID] = observation.writes
	}
	delete(a.capturedJobs, record.ID)
	a.jobs.Forget(record.ID)
	return nil
}
