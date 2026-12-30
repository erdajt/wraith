package ui

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

// shower is a package whose tool leaves its job running and says later how it ended, with rows of its own.
const shower = `
package.preload.shower = function() return { setup = function()
 wraith.tools.register("work", {
  description = "run a command", inline = true, long = true, references = true,
  parameters = { type = "object", additionalProperties = false, required = { "command" }, properties = { command = { type = "string" } } },
  run = function(ctx)
   wraith.jobs.start({ command = ctx.data.arguments.command }, function()
    wraith.tools.meanwhile(ctx.invocation.id, { text = "it runs on", summary = "still at work", detail = "the first lines", facts = { "since now" }, after_ms = 1 })
   end)
  end,
 })
 wraith.tools.register("look", {
  description = "look", inline = true, parameters = { type = "object" },
  run = function(ctx)
   wraith.invocation.finish(ctx.invocation.id, { text = "told", summary = "looked", detail = "at private.example\n" .. string.rep("long line\n", 8000), facts = { "from\nprivate.example" } })
  end,
 })
 wraith.events.on("jobs_changed", function(ctx)
  for _, job in ipairs(ctx.data.items) do
   if job.owner == "shower" and not job.running then
    wraith.conversations.tell({ session = job.session, job = job.id, text = "it ended well", shown = "work is over", detail = "found private.example\nand more", facts = { "exit 0" } }, function() end)
   end
  end
 end)
end } end
wraith.plugins.load("shower")`

// openedRows is what the conversation shows with every row open.
func openedRows(a *App) string {
	for i := range a.Session.Messages {
		a.thinkingExpanded["row:"+a.thinkingKey(i)] = true
	}
	var rows []string
	for _, line := range a.transcript(200) {
		rows = append(rows, ansi.Strip(line.Text))
	}
	return strings.Join(rows, "\n")
}

// TestAPackageSaysWhatARowShows keeps what the user sees apart from what the assistant reads, and lets the row that says
// how a job ended stand for the one that said it goes on, whether the tool waited for the job or answered at once.
func TestAPackageSaysWhatARowShows(t *testing.T) {
	t.Run("waits", func(t *testing.T) { showsRows(t, shower) })
	t.Run("answers", func(t *testing.T) {
		showsRows(t, strings.NewReplacer("wraith.tools.meanwhile(", "wraith.invocation.finish(", ", after_ms = 1", "").Replace(shower))
	})
}

func showsRows(t *testing.T, source string) {
	t.Helper()
	a, _ := gatedApp(t)
	loadPlugins(t, a, source)
	a.Client = a.providerClient(a.Config)
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	sent := modelCalls(a, func(string) string { return "noted" })
	signal, open := latch(t)
	cmd, id := makes(a, "work", `{"command":"`+signal+`"}`)
	var before string
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(answersTo(a.Session, id)) == 1 && !a.busy }); err != nil {
			return err
		}
		loop(func() tea.Cmd { before = openedRows(a); return nil })
		open()
		if err := settled(ctx, loop, func() bool { return len(holding(a.Session, "it ended well")) == 1 && !a.busy }); err != nil {
			return err
		}
		for looked := range 2 {
			loop(func() tea.Cmd { return requestsTool(a, "look", `{}`) })
			if err := settled(ctx, loop, func() bool { return len(holding(a.Session, "told")) == looked+1 && !a.busy }); err != nil {
				return err
			}
		}
		return nil
	})

	for _, shown := range []string{"still at work", "the first lines", "since now", "job "} {
		if !strings.Contains(before, shown) {
			t.Errorf("while it runs %q is missing:\n%s", shown, before)
		}
	}
	after := openedRows(a)
	for _, shown := range []string{"work is over", "found private.example", "and more", "exit 0", "looked", "at private.example", "from private.example", "the rest is not kept"} {
		if !strings.Contains(after, shown) {
			t.Errorf("%q is missing", shown)
		}
	}
	if strings.Count(after, "looked") != 2 {
		t.Error("rows of different calls stand for each other")
	}
	if strings.Contains(after, "still at work") || strings.Contains(after, "it ended well") {
		t.Errorf("too much is shown:\n%.2000s", after)
	}

	last := ""
	for len(sent) > 0 {
		last = <-sent
	}
	if !strings.Contains(last, "it runs on") || !strings.Contains(last, "it ended well") || !strings.Contains(last, "told") {
		t.Errorf("the assistant misses something: %s", last)
	}
	for _, kept := range []string{"the first lines", "since now", "and more", "long line", "exit 0"} {
		if strings.Contains(last, kept) {
			t.Errorf("the assistant is sent %q", kept)
		}
	}
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"it ended well", "told"} {
		for _, m := range holding(saved, text) {
			if e := m.Evidence; !strings.Contains(e.Detail, "wraith::TARGET") || strings.Contains(e.Detail+strings.Join(e.Facts, ""), "private.example") || len(e.Detail) > rowKept+64 {
				t.Errorf("%q is saved with %.200q and %q", text, e.Detail, e.Facts)
			}
		}
	}
}

// TestALongDetailOfARowIsCut at the end of a line, or of a letter when it is one line.
func TestALongDetailOfARowIsCut(t *testing.T) {
	a := fixture(t)
	for detail, want := range map[string]int{"a" + strings.Repeat("é", 40000): rowKept - 1, strings.Repeat(strings.Repeat("l", 999)+"\n", 80): 65*1000 - 1} {
		row := session.Evidence{Detail: detail}
		a.hideRow(&row)
		kept, _, cut := strings.Cut(row.Detail, "\n… the rest is not kept")
		if !cut || len(kept) != want || !utf8.ValidString(kept) {
			t.Fatalf("%d of %d bytes, cut %t", len(kept), len(detail), cut)
		}
	}
}
