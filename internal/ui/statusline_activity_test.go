package ui

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

func TestStatuslineActivityUsesPublishedWorkAndDecisions(t *testing.T) {
	a := statuslineApp(t, `{ logos = false, corner = false, latest_prompt = false, separators = "plain",
	sections = { a = { "activity" }, b = {}, c = {}, x = {}, y = {}, z = {} },
	styles = { a = { background = "bg" } } }`, inlineTools)
	a.width, a.height, a.visualMode = 50, 30, "visual"
	a.generation, a.agentStopped = session.ID(), false
	a.pendingTool = &contextual.ToolRequest{Tool: "extension", Name: "lookup", Arguments: []byte(`{"key":"alpha"}`)}
	first := a.runPendingTool()
	told(t, a)
	if a.busy || strings.TrimSpace(footer(a)) != "running lookup" {
		t.Fatalf("inline tool missing from published footer: %q", footer(a))
	}
	before, _ := a.surfaceRegion("footer")
	listeners := len(a.plugins.Manifest().Listeners["status_changed"])
	for _, frame := range []int{3, 8} {
		a.frame = a.workingSince + frame
		told(t, a)
		a.View()
		after, _ := a.surfaceRegion("footer")
		if after.ID != before.ID || after.Revision != before.Revision || len(a.plugins.Manifest().Listeners["status_changed"]) != listeners {
			t.Fatal("visual frame redrew the semantic statusline")
		}
	}
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.call != nil && a.call.result != nil })
	})

	for _, kind := range []string{"read", "create"} {
		if kind == "read" {
			a.call.result = &toolReplyMsg{read: &fileRead{Path: "main.py"}}
		} else {
			a.call.result = &toolReplyMsg{change: &fileChange{Path: "main.py", prepared: true}}
		}
		told(t, a)
		if line := strings.TrimSpace(footer(a)); line != kind+" main.py · waiting for approval" {
			t.Fatalf("approval lost authoritative activity: %q", line)
		}
	}

	a.call = nil
	id := session.ID()
	record := runner.Record{ID: id, Session: a.Session.ID, Generation: a.generation, Title: "CI completion", Source: "extension:lookup", AgentRequested: true, Command: "fixture", Directory: a.Directory}
	if err := a.jobs.StartTask(context.Background(), record, time.Minute, func(ctx context.Context, _ io.Writer) error {
		<-ctx.Done()
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	a.awaited[id] = time.Now()
	told(t, a)
	if line := strings.TrimSpace(footer(a)); line != "waiting for CI completion" {
		t.Fatalf("waited job title did not reach footer: %q", line)
	}
	delete(a.awaited, id)

	a.busy, a.phase, a.queued = true, "responding", []string{"next"}
	told(t, a)
	if line := strings.TrimSpace(footer(a)); line != "responding · 1 queued" {
		t.Fatalf("queue or active phase changed: %q", line)
	}
	a.agentStopped = true
	told(t, a)
	if line := strings.TrimSpace(footer(a)); line != "1 queued" {
		t.Fatalf("empty authoritative activity revived stale phase: %q", line)
	}
	a.busy, a.queued = false, nil
	told(t, a)
	if line := strings.TrimSpace(footer(a)); line != "" {
		t.Fatalf("idle footer retained activity: %q", line)
	}
}

func TestStatuslineActivityKeepsLegacyHostFallback(t *testing.T) {
	a := statuslineFixture(t, `wraith.commands.create("check-activity", function()
	local activity = require("wraith.statusline.components").activity
	local supported = wraith.capabilities.activity_status
	for _, case in ipairs({
		{ true, { busy = true, phase = "stale", activity = "", queued = 2 }, "2 queued" },
		{
			true,
			{ busy = false, phase = "", activity = "read main.py · waiting for approval" },
			"read main.py · waiting for approval",
		},
		{ false, { busy = true, phase = "thinking", queued = 2 }, "thinking · 2 queued" },
		{ false, { busy = false, phase = "stale", queued = 0 }, false },
	}) do
		wraith.capabilities.activity_status = case[1] or nil
		local text, style = activity(case[2])
		assert((text or false) == case[3])
		assert(style.foreground == "accent")
	end
	wraith.capabilities.activity_status = supported
	wraith.notify("activity compatibility passed")
end)`)
	applyPluginEvents(t, a, a.runCommand("check-activity"))
	if a.notice != "activity compatibility passed" {
		t.Fatalf("actual component compatibility failed: %q", a.notice)
	}
}
