package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// eventResults runs what an update returned and gives back the results of one event.
func eventResults(cmd tea.Cmd, event string) []pluginResultMsg {
	if cmd == nil {
		return nil
	}
	var results []pluginResultMsg
	switch message := cmd().(type) {
	case tea.BatchMsg:
		for _, child := range message {
			results = append(results, eventResults(child, event)...)
		}
	case pluginResultMsg:
		if message.Event == event {
			results = append(results, message)
		}
	}
	return results
}

// TestAStateOvertakenByANewerOneIsAnnouncedAgain lets listeners draw the present state last, whatever order their
// results get here in.
func TestAStateOvertakenByANewerOneIsAnnouncedAgain(t *testing.T) {
	for _, tc := range []struct{ late, newer, again string }{
		{"status_changed", "status_changed", "status_changed"},
		{"ready", "status_changed", "status_changed"},
		{"session_changed", "status_changed", "session_changed"},
		{"window_changed", "window_changed", "window_changed"},
		{"buffer_changed", "buffer_changed", "buffer_changed"},
		{"jobs_changed", "jobs_changed", "jobs_changed"},
		{"terminals_changed", "terminals_changed", "terminals_changed"},
		{"conversations_changed", "conversations_changed", "conversations_changed"},
	} {
		t.Run(tc.late, func(t *testing.T) {
			a := pluginFixture(t, `
for _, event in ipairs({ "`+tc.late+`", "`+tc.newer+`" }) do
	wraith.events.on(event, function(ctx)
		if not (ctx.data and ctx.data.silent) then
			wraith.notify("drawn")
		end
	end)
end`)
			call := func(event string, data map[string]any) pluginResultMsg {
				return a.callPluginData("", event, "", data, nil)().(pluginResultMsg)
			}
			apply := func(m pluginResultMsg) int {
				_, cmd := a.Update(m)
				results := eventResults(cmd, tc.again)
				for _, result := range results {
					a.Update(result)
				}
				return len(results)
			}
			_, cmd := a.Update(nil)
			for _, result := range eventResults(cmd, tc.again) {
				a.Update(result)
			}

			silent := call(tc.late, map[string]any{"silent": true})
			older, newer := call(tc.late, nil), call(tc.newer, nil)
			if apply(newer) != 0 {
				t.Fatal("a result that comes in order is followed by another event")
			}
			if apply(silent) != 0 {
				t.Fatal("a late result that drew nothing is followed by another event")
			}
			if again := apply(older); again != 1 {
				t.Fatalf("listeners were told %d times after a late result", again)
			}
			if _, cmd := a.Update(nil); len(eventResults(cmd, tc.again)) != 0 {
				t.Fatal("the state is announced without end")
			}
		})
	}
}

// TestALateDrawingInACallbackOfItsOwnIsNoticed holds the order of what observers leave to a callback as well, and tells
// them again when that callback could not run.
func TestALateDrawingInACallbackOfItsOwnIsNoticed(t *testing.T) {
	a := pluginFixture(t, `
wraith.events.on("status_changed", function()
	wraith.schedule(function() wraith.notify("drawn") end)
end)`)
	heard := func() pluginScheduledMsg {
		return a.applyPluginResult(a.callPlugin("", "status_changed", "")().(pluginResultMsg))().(pluginScheduledMsg)
	}
	older := a.runPluginSchedule(heard())().(pluginResultMsg)
	newer := a.runPluginSchedule(heard())().(pluginResultMsg)
	a.statusSeen = "announced"
	if a.applyPluginResult(newer); a.statusSeen == "" || a.notice != "drawn" {
		t.Fatalf("a drawing that comes in order counts as late: %q", a.notice)
	}
	if a.applyPluginResult(older); a.statusSeen != "" {
		t.Fatal("the older drawing stays on screen")
	}

	last := heard()
	a.statusSeen, a.pluginDepth = "announced", 8
	if a.runPluginSchedule(last); a.statusSeen != "" {
		t.Fatal("a drawing that could not run is not made up for")
	}
}

// TestAnOlderDrawingThatStopsHalfwayIsNoticed covers results that end early or in steps after they drew.
func TestAnOlderDrawingThatStopsHalfwayIsNoticed(t *testing.T) {
	a := pluginFixture(t, `
wraith.events.on("status_changed", function()
	wraith.notify("drawn")
	wraith.jobs.list({}, function() end)
end)`)
	call := func() pluginResultMsg {
		m := a.callPlugin("", "status_changed", "")().(pluginResultMsg)
		if m.Result.Err != nil || len(m.Result.Effects) != 2 {
			t.Fatalf("the listener failed: %+v", m.Result)
		}
		return m
	}
	refused := []plugin.Effect{{Name: "invocation.reply"}}

	for _, tc := range []struct {
		name string
		late func(older pluginResultMsg) pluginResultMsg
	}{
		{"an effect is refused", func(m pluginResultMsg) pluginResultMsg {
			m.Result.Effects = append(m.Result.Effects[:1:1], refused...)
			return m
		}},
		{"a child is refused", func(m pluginResultMsg) pluginResultMsg {
			child := m
			m.Result.Effects, m.Drew = nil, true
			child.Event, child.Parent, child.Result.Effects = "test.step", &m, refused
			return child
		}},
		{"nothing is left after a step", func(m pluginResultMsg) pluginResultMsg {
			return a.applyPluginResult(m)().(tea.BatchMsg)[1]().(pluginResultMsg)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			older, newer := call(), call()
			newer.Result.Effects = newer.Result.Effects[:1]
			a.statusSeen = "announced"
			if a.applyPluginResult(newer); a.statusSeen == "" {
				t.Fatal("a result that comes in order counts as late")
			}
			if a.applyPluginResult(tc.late(older)); a.statusSeen != "" {
				t.Fatal("the older drawing stays on screen")
			}
		})
	}
}

// TestListenersThatWorkInStepsAreNotToldAgainAndAgain has two changes overlap whose listener emits before it draws.
// they make eight callbacks, and a few more when their results really swap.
func TestListenersThatWorkInStepsAreNotToldAgainAndAgain(t *testing.T) {
	a := pluginFixture(t, `
local heard = 0
wraith.events.on("test.step", function() end)
wraith.events.on("status_changed", function()
	heard = heard + 1
	for _ = 1, 3 do
		wraith.events.emit("test.step", {})
	end
	wraith.notify(heard == 2 and "complete" or "drawn")
end)`)
	a.statusSeen = a.statusMark() + strings.Join(a.pluginManifest.Listeners["status_changed"], ",")
	before := a.pluginOrder
	runScheduledProgram(t, a, tea.Batch(a.callPlugin("", "status_changed", ""), a.callPlugin("", "status_changed", "")))
	if calls := a.pluginOrder - before; calls > 16 {
		t.Fatalf("two changes and their steps made %d callbacks", calls)
	}
}
