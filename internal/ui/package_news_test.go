package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// teller tells a conversation what its command is given, and says what came of it. a job is told of when it ended.
const teller = `
package.preload.teller = function() return { setup = function()
 local function tell(options)
  wraith.conversations.tell(options, function(ctx)
   wraith.notify(ctx.data.ok and ctx.data.result.status or "refused " .. ctx.data.error.code)
  end)
 end
 wraith.commands.create("tell", function(ctx)
  tell(assert(loadstring("return " .. ctx.argument))())
 end, "tell a conversation", { arguments = true })
 wraith.events.on("jobs_changed", function(ctx)
  wraith.schedule(function()
   for _, job in ipairs(ctx.data.items) do
    if job.owner == "teller" and not job.running then
     tell { session = job.session, job = job.id, text = "the job ended with " .. job.exit_code, shown = "job over", wake = true }
    end
   end
  end)
 end)
 wraith.tools.register("start", {
  description = "start a job", inline = true,
  parameters = { type = "object", additionalProperties = false, required = { "command" }, properties = { command = { type = "string" } } },
  run = function(ctx)
   wraith.jobs.start({ command = ctx.data.arguments.command }, function()
    tell { session = ctx.data.session, key = "began", text = "the job began" }
    wraith.invocation.finish(ctx.invocation.id, "started")
   end)
  end,
 })
end } end
wraith.plugins.load("teller")`

// tells runs the command of the teller for a conversation.
func tells(a *App, id, options string) func() tea.Cmd {
	return func() tea.Cmd { return a.runCommand(fmt.Sprintf("tell { session = %q, %s }", id, options)) }
}

// holding is what a conversation holds of a text.
func holding(s session.Session, text string) (found []session.Message) {
	for _, m := range s.Messages {
		if strings.Contains(m.Content, text) {
			found = append(found, m)
		}
	}
	return found
}

// TestAPackageTellsAConversationOnce saves the message before the package hears of it, and knows it afterwards.
func TestAPackageTellsAConversationOnce(t *testing.T) {
	a := pluginFixture(t, teller)
	private(a, "TARGET=private.example")
	a.popup = nil
	seen := modelCalls(a, func(string) string { return "noted" })
	id := a.Session.ID
	a.agentStopped = false
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(tells(a, id, `key = "1", text = "private.example is up", shown = "it is up"`))
		if err := settled(ctx, loop, func() bool { return a.notice == "told" }); err != nil {
			return err
		}
		loop(tells(a, id, `key = "1", text = "again"`))
		if err := settled(ctx, loop, func() bool { return a.notice == "known" }); err != nil {
			return err
		}
		loop(tells(a, id, `key = "2", text = "look at it", wake = true`))
		return sent(ctx, seen, "look at it")
	})
	saved, err := a.Store.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	up := holding(saved, "wraith::TARGET is up")
	if len(up) != 1 || up[0].Role != "notice" || up[0].Shown != "it is up" || up[0].Call != nil || len(holding(saved, "again")) != 0 || len(holding(saved, "private.example")) != 0 {
		t.Fatalf("saved %+v", saved.Messages)
	}
	if !slices.Equal(saved.DeliveredRuns, []string{"teller:1", "teller:2"}) || len(a.tellings) != 0 {
		t.Fatalf("told %v, %d wait", saved.DeliveredRuns, len(a.tellings))
	}
}

// TestAMessageWaitsForItsConversation while it is replaced, cannot be saved or has a dialog open, as long as it takes.
func TestAMessageWaitsForItsConversation(t *testing.T) {
	for name, hold := range map[string]func(*testing.T, *App) (release func() tea.Cmd){
		"replaced": func(t *testing.T, a *App) func() tea.Cmd {
			before := a.Session
			if err := a.Store.Save(before); err != nil {
				t.Fatal(err)
			}
			a.Session = session.New(before.Model)
			return func() tea.Cmd { a.Session = before; return nil }
		},
		"not saved": func(t *testing.T, a *App) func() tea.Cmd {
			if err := a.Store.Save(a.Session); err != nil {
				t.Fatal(err)
			}
			restore := blockDraftSave(t, a, a.Session.ID)
			return func() tea.Cmd { restore(); a.owedAfter = time.Time{}; return nil }
		},
		"dialog": func(_ *testing.T, a *App) func() tea.Cmd {
			a.showText("help", "help", "text")
			return func() tea.Cmd { a.popup = nil; return nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, teller)
			id := a.Session.ID
			var release func() tea.Cmd
			runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				loop(tells(a, id, `key = "1", text = "news"`))
				if err := settled(ctx, loop, func() bool {
					if len(a.tellings) == 1 && release == nil {
						release = hold(t, a)
					}
					return release != nil
				}); err != nil {
					return err
				}
				for range 3 {
					loop(func() tea.Cmd { _, cmd := a.Update(tick(time.Now())); return cmd })
				}
				waits := false
				loop(func() tea.Cmd { waits = len(a.tellings) == 1 && a.notice != "told"; return release() })
				if !waits {
					return errors.New("it did not wait")
				}
				return settled(ctx, loop, func() bool { return a.notice == "told" && len(holding(a.Session, "news")) == 1 })
			})
		})
	}
}

// TestAMessageIsRefused for a conversation that is not open and a job that is not the package's, and dropped with the
// package or when it takes the message back.
func TestAMessageIsRefused(t *testing.T) {
	a := pluginFixture(t, teller)
	requests(a)
	id := a.Session.ID
	other := endedRun(a, id, "", time.Now())
	r := a.pendingRuns[other]
	r.Owner = "somebody"
	a.pendingRuns[other] = r
	beside := &conversation{Session: session.New(a.Session.Model), Client: a.Client, Info: a.Info, Variables: a.Variables, busy: true}
	a.background = map[string]*conversation{beside.Session.ID: beside}
	elsewhere := endedRun(a, beside.Session.ID, "", time.Now())
	r = a.pendingRuns[elsewhere]
	r.Owner = "teller"
	a.pendingRuns[elsewhere] = r
	a.loading = true
	rested := &conversation{Session: session.New(a.Session.Model), Client: a.Client, Info: a.Info, Variables: a.Variables, ended: true}
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		own := a.shown
		loop(func() tea.Cmd { a.show(rested); return nil })
		loop(tells(a, rested.Session.ID, `key = "1", text = "news", wake = true`))
		if err := settled(ctx, loop, func() bool { return a.notice == "refused resting" }); err != nil {
			return fmt.Errorf("at rest on screen: %w", err)
		}
		loop(func() tea.Cmd { a.show(own); a.notice = ""; return nil })
		for _, c := range [][3]string{
			{session.ID(), `key = "1", text = "news"`, "refused resting"},
			{id, `job = "` + other + `", text = "news"`, "refused not_found"},
			{id, `job = "` + elsewhere + `", text = "news"`, "refused not_found"},
		} {
			loop(func() tea.Cmd { a.notice = ""; return tells(a, c[0], c[1])() })
			if err := settled(ctx, loop, func() bool { return a.notice == c[2] }); err != nil {
				return fmt.Errorf("%s: %w", c[2], err)
			}
		}
		loop(func() tea.Cmd {
			delete(a.background, beside.Session.ID)
			delete(a.pendingRuns, elsewhere)
			a.tellings = nil
			return nil
		})
		for i := range maxNews {
			loop(tells(a, id, fmt.Sprintf(`key = "%d", text = "news"`, i)))
		}
		if err := settled(ctx, loop, func() bool { return len(a.tellings) == maxNews }); err != nil {
			return err
		}
		loop(tells(a, id, `key = "more", text = "news"`))
		if err := settled(ctx, loop, func() bool { return a.notice == "refused limit" }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			query := a.tellings[0].state.query
			a.cancelWorkspaceQuery(a.plugins, query.Owner, query.Lease, query.ID)
			return nil
		})
		if err := settled(ctx, loop, func() bool { return a.notice == "refused cancelled" && len(a.tellings) == maxNews-1 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.dropPackages() })
		return settled(ctx, loop, func() bool { return len(a.tellings) == 0 })
	})
	if len(holding(a.Session, "news")) != 0 {
		t.Fatalf("told all the same: %+v", a.Session.Messages)
	}
}

// TestAnAgentWaitsForWhatAPackageHasToSay about a job that ended, unless nobody is there to say it.
func TestAnAgentWaitsForWhatAPackageHasToSay(t *testing.T) {
	for owner, waits := range map[string]bool{"teller": true, "gone": false} {
		a := pluginFixture(t, teller)
		c := &conversation{Session: session.New(a.Session.Model), generation: session.ID()}
		c.Session.Messages = []session.Message{{Role: "assistant", Content: "done"}}
		a.background = map[string]*conversation{c.Session.ID: c}
		id := endedRun(a, c.Session.ID, "", time.Now())
		r := a.pendingRuns[id]
		r.Owner = owner
		a.pendingRuns[id] = r
		if a.within(c, a.settle); c.ended == waits {
			t.Errorf("%s: ended %t", owner, c.ended)
		}
		a.settledRuns[id] = true
		a.within(c, a.deliver)
		if a.within(c, a.settle); !c.ended {
			t.Errorf("%s: it goes on although the job is settled", owner)
		}
	}
}

// TestAnAgentHearsHowTheJobOfAPackageEnded before it comes to rest, once, with a model call after it.
func TestAnAgentHearsHowTheJobOfAPackageEnded(t *testing.T) {
	a := pluginFixture(t, teller)
	seen := modelCalls(a, func(all string) string {
		switch {
		case strings.Contains(all, "the job ended with 3"):
			return "it failed"
		case strings.Contains(all, "started"):
			return "waiting"
		}
		return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"start\",\"arguments\":{\"command\":\"exit 3\"}}\n```"
	})
	c, first, err := a.startConversation(conversationSpec{Prompt: "run it", run: handed()})
	if err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "the job ended with 3"); err != nil {
			return err
		}
		return settled(ctx, loop, func() bool { return c.ended })
	})
	over := holding(c.Session, "the job ended")
	if len(holding(c.Session, "the job began")) != 1 {
		t.Fatalf("what a call told is lost with it: %+v", c.Session.Messages)
	}
	report := reported(c)
	if len(over) != 1 || over[0].Evidence.Title != "job over" || report.Reply != "it failed" || len(a.unsettled()) != 0 {
		t.Fatalf("%+v, told %+v", report, over)
	}
}

// TestAMessageTheUserAskedForIsAnswered after they stopped the turn, where another is only saved, and is nothing a call
// can claim.
func TestAMessageTheUserAskedForIsAnswered(t *testing.T) {
	a := pluginFixture(t, teller+`
wraith.tools.register("claim", { description = "claim", inline = true, parameters = { type = "object", properties = {} },
	run = function(ctx)
		wraith.conversations.tell({ session = ctx.data.session, key = "claim", text = "claimed", wake = true, asked = true }, function(told)
			wraith.invocation.finish(ctx.invocation.id, told.data.ok and "taken" or told.data.error.message)
		end)
	end })`)
	seen := modelCalls(a, func(string) string { return "noted" })
	id := a.Session.ID
	a.generation, a.agentStopped = session.ID(), true
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(tells(a, id, `key = "1", text = "by itself", wake = true`))
		if err := settled(ctx, loop, func() bool { return a.notice == "told" }); err != nil {
			return err
		}
		if len(seen) != 0 || !a.agentStopped {
			t.Error("a package woke an assistant the user had stopped")
		}
		loop(tells(a, id, `key = "2", text = "asked for", wake = true, asked = true`))
		if err := settled(ctx, loop, func() bool { return len(holding(a.Session, "noted")) == 1 && !a.busy }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			quiet(a)
			cmd, _ := makes(a, "claim", `{}`)
			return cmd
		})
		return settled(ctx, loop, func() bool { return len(holding(a.Session, "nothing is what the user asked for")) == 1 && !a.busy })
	})
	if asked := drained(seen); !strings.Contains(asked[0], "by itself") || !strings.Contains(asked[0], "asked for") || len(holding(a.Session, "claimed")) != 0 {
		t.Fatalf("asked %q, saved %+v", asked, a.Session.Messages)
	}
}
