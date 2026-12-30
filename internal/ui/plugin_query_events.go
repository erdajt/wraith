package ui

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

type workspaceEventState struct {
	runtime      *plugin.Runtime
	config       *config.Config
	chosen       []string
	fingerprints map[string][32]byte
	pending      map[string]map[string]any
	jobIDs       []string
	removed      []string
	rested       []any
	ends         int
	sequence     uint64
}

// workspaceEventNames are the events that tell a whole state again whenever it changed.
var workspaceEventNames = []string{"jobs_changed", "terminals_changed", "environment_changed", "conversations_changed"}

// observeWorkspaceServices records bounded resync state before native updates can forget completed jobs.
// who listens is part of what is compared, so a listener that registers later is told the state it missed.
func (a *App) observeWorkspaceServices() {
	state := &a.workspaceEvents
	if state.runtime != a.plugins || state.pending == nil {
		*state = workspaceEventState{runtime: a.plugins, fingerprints: map[string][32]byte{}, pending: map[string]map[string]any{}}
	}
	if a.plugins == nil {
		return
	}
	a.observeConfig()
	jobs, ids := []any{}, []string{}
	if a.jobs != nil {
		records := []runner.Record{}
		for _, job := range a.jobs.Snapshot() {
			r := job.Record
			if r.Owner != "" && !r.Finished.IsZero() {
				if a.observed(r) {
					continue
				}
				r.Finished, r.Status, r.ExitCode = time.Time{}, "running", 0
			}
			records = append(records, r)
		}
		for _, record := range append(records, a.unsettled()...) {
			if a.starting(record.ID) {
				continue
			}
			ids = append(ids, record.ID)
			waiting := a.waitsOn(record.ID)
			item := map[string]any{
				"id": record.ID, "session": record.Session, "status": record.Status,
				"observed_bytes": record.Observed, "truncated": record.Truncated,
				"share_output": record.ShareOutput, "output_hidden": record.OutputHidden,
				"label": session.Brief(record.Title, toolName(record), record.Command), "tool": toolName(record),
				"running": record.Finished.IsZero(), "waiting": waiting && record.Finished.IsZero(), "started_ms": record.Started.UnixMilli(),
			}
			if record.Owner != "" {
				item["owner"], item["exit_code"], item["waiting"] = record.Owner, record.ExitCode, waiting
				if len(record.Data) > 0 {
					item["data"] = record.Data
				}
			}
			if toolName(record) == "" {
				item["command"] = session.Brief("", "", record.Command)
			}
			jobs = append(jobs, item)
		}
	}
	slices.Sort(ids)
	slices.SortFunc(jobs, func(left, right any) int {
		return strings.Compare(left.(map[string]any)["id"].(string), right.(map[string]any)["id"].(string))
	})
	for _, id := range state.jobIDs {
		if !slices.Contains(ids, id) && !slices.Contains(state.removed, id) && len(state.removed) < 128 {
			state.removed = append(state.removed, id)
		}
	}
	state.jobIDs = ids
	terminals := a.terminalItems()
	inventory, err := a.Variables.Inventory()
	variables := []any{}
	if err == nil {
		var entries []struct{ Name string }
		if json.Unmarshal([]byte(inventory), &entries) == nil {
			for _, entry := range entries {
				variables = append(variables, entry.Name)
			}
		}
	}
	groups := map[string]any{"jobs_changed": jobs, "terminals_changed": terminals, "environment_changed": variables, "conversations_changed": a.conversationItems()}
	for _, event := range workspaceEventNames {
		items := groups[event]
		encoded, _ := json.Marshal(map[string]any{"items": items, "session": a.Session.ID, "directory": a.Directory, "listeners": a.pluginManifest.Listeners[event]})
		if event == "environment_changed" {
			encoded = append(encoded, []byte(inventory+a.Config.Environment.Scope)...)
		}
		if event == "conversations_changed" {
			encoded = strconv.AppendInt(encoded, int64(state.ends), 10)
		}
		fingerprint := sha256.Sum256(encoded)
		if state.fingerprints[event] == fingerprint {
			continue
		}
		state.fingerprints[event] = fingerprint
		state.sequence++
		state.pending[event] = map[string]any{
			"sequence": state.sequence, "items": items, "session": a.Session.ID,
			"directory": a.Directory, "resync": true,
		}
		if event == "environment_changed" {
			state.pending[event]["scope"] = a.Config.Environment.Scope
		}
	}
}

// flushWorkspaceEvents retries coalesced observations without retaining private command output.
func (a *App) flushWorkspaceEvents() tea.Cmd {
	state := &a.workspaceEvents
	if state.runtime != a.plugins || a.plugins == nil {
		return nil
	}
	commands := []tea.Cmd{}
	for _, event := range append(slices.Clone(workspaceEventNames), "config_changed") {
		data := state.pending[event]
		if data == nil {
			continue
		}
		if event == "jobs_changed" {
			data["removed"] = slices.Clone(state.removed)
		}
		if event == "conversations_changed" {
			data["rested"] = append([]any{}, state.rested...)
		}
		command, err := a.queuePluginData("", event, "", data, nil)
		if errors.Is(err, plugin.ErrQueueFull) {
			continue
		}
		delete(state.pending, event)
		if event == "jobs_changed" {
			state.removed = nil
		}
		if event == "conversations_changed" {
			state.rested = nil
		}
		if err != nil {
			a.notice = "lua workspace event: " + err.Error()
		} else {
			commands = append(commands, command)
		}
	}
	return tea.Batch(commands...)
}
