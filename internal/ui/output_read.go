package ui

import (
	"context"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

type outputReadState struct {
	owner               *conversation
	pending             *contextual.ToolRequest
	request             contextual.ToolRequest
	runtime             *plugin.Runtime
	session, generation string
	mode                string
	variables           variables.Snapshot
	cancel              context.CancelFunc
	result              *outputReadMsg
}

type outputReadMsg struct {
	state    *outputReadState
	text     string
	evidence *session.Evidence
}

// readToolOutput projects detached output while holding the shared source budget.
func readToolOutput(ctx context.Context, state *outputReadState, scans *workspaceScanStore, history runner.History, record runner.Record, budget int) outputReadMsg {
	result := outputReadMsg{state: state, text: "task tool denied: command is not in this conversation"}
	err := scans.readSource(ctx, func() error {
		if record.ID == "" {
			var err error
			record, err = history.LoadBounded(ctx, state.request.ID, 64<<20)
			if err != nil {
				return err
			}
		}
		if record.Session != state.session {
			return nil
		}
		if !record.ShareOutput || record.OutputHidden {
			result.text = "task tool denied: output withheld by user"
			return nil
		}
		page, err := runner.ReadOutputContext(ctx, record, state.request.Lines(), state.variables)
		if err != nil {
			return err
		}
		size := 0
		for index, line := range page.Lines {
			if len(line.Text)+40 > budget {
				page.Lines[index].Text = "[line exceeds output budget; inspect local history]"
				line = page.Lines[index]
				page.Truncated = true
			}
			size += len(line.Text) + 40
			if size > budget {
				page.Next, page.Truncated = line.Number, true
				page.Lines = page.Lines[:index]
				break
			}
		}
		result.evidence = &session.Evidence{ID: record.ID, Kind: "output", Status: record.Status, ExitCode: record.ExitCode, Page: &page}
		return ctx.Err()
	})
	if err != nil {
		result.text = "task tool rejected: " + err.Error()
		result.evidence = nil
	}
	return result
}
