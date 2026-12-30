package ui

import (
	"context"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/variables"
)

// publisher is a package that publishes a value when it is set up and with its command.
const publisher = `
package.preload.publisher = function() return { setup = function()
 wraith.status.set("mode", { text = "on private.example", data = { n = 1, at = "private.example\27[31m" } })
 wraith.commands.create("publish", function(ctx)
  for key in ctx.argument:gmatch("%S+") do wraith.status.set(key, { text = ("x"):rep(1000) }) end
 end, "publish", { arguments = true })
 wraith.commands.create("crowd", function(ctx)
  for i = 1, 9 do
   if ctx.argument == "" then wraith.status.set("k" .. i, { text = "x" }) else wraith.status.clear("k" .. i) end
  end
 end, "crowd", { arguments = "optional" })
 wraith.commands.create("withdraw", function() wraith.status.clear("mode") end)
end } end
local draws = 0
wraith.plugins.load("publisher")
wraith.events.on("status_changed", function(ctx)
 draws = draws + 1
 local mode = (ctx.status.values.publisher or {}).mode
 wraith.status.set("seen", { text = mode and mode.text .. " " .. mode.data.n .. (mode.data.at or "") or "nothing" })
end)
local readied = 0
wraith.events.on("ready", function()
 readied = readied + 1
 wraith.status.set("readied", { text = tostring(readied) })
end)
wraith.commands.create("count", function() wraith.status.set("draws", { text = "", data = draws }) end)
wraith.commands.create("drop", function() wraith.plugins.unload("publisher") end)`

// TestAStatusValueStandsInTheHeader when its package says so, in its order and cut to its share of the width.
func TestAStatusValueStandsInTheHeader(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("publish", function(ctx)
 wraith.status.set("b", { text = "WATCH", header = "warn" })
 wraith.status.set("a", { text = "CALM" .. ctx.argument, header = "second" })
 wraith.status.set("c", { text = "quiet" })
end, "publish", { arguments = "optional" })`)
	header := func() string { return ansi.Strip(a.headerLine(a.Config.Palette(), 120)) }
	applyPluginEvents(t, a, a.runCommand("publish"))
	if drawn := header(); !strings.Contains(drawn, "MANUAL WATCH CALM") || strings.Contains(drawn, "quiet") {
		t.Fatal(drawn)
	}
	applyPluginEvents(t, a, a.runCommand("publish "+strings.Repeat("m", 100)))
	if drawn := header(); ansi.StringWidth(drawn) != 120 || !strings.Contains(drawn, "mm…") {
		t.Fatal(drawn)
	}
}

// TestAPackagePublishesStatusValues shows them to every package from the start, without private values, until they are
// withdrawn or their package goes, and does not call a listener again for what it left as it was.
func TestAPackagePublishesStatusValues(t *testing.T) {
	a := pluginFixture(t, publisher)
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "HOST", Value: "private.example"}}, nil)
	value := func(owner, key string) string { return a.publishedValues()[owner][key].Text }
	runWorkspace(t, a, a.callPlugin("", "ready", ""), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return value("init.lua", "seen") == "on wraith::HOST 1wraith::HOST" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("publish mode") })
		if err := settled(ctx, loop, func() bool {
			return len(value("publisher", "mode")) == 1000
		}); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("withdraw") })
		if err := settled(ctx, loop, func() bool { return value("init.lua", "seen") == "nothing" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("crowd") })
		if err := settled(ctx, loop, func() bool {
			return strings.Contains(a.notice, "publishes more than there is room for") && value("publisher", "k8") != "" && value("publisher", "k9") == ""
		}); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.notice = ""; return a.runCommand("crowd over") })
		if err := settled(ctx, loop, func() bool { return len(a.publishedValues()["publisher"]) == 0 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("publish a b c d e f g h i") })
		if err := settled(ctx, loop, func() bool {
			return strings.Contains(a.notice, "publishes more than there is room for") && value("publisher", "h") != "" && value("publisher", "i") == ""
		}); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			ready := a.announceReady()
			a.Prompt.Set("typed early")
			return ready
		})
		if err := settled(ctx, loop, func() bool { return value("init.lua", "readied") == "2" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("drop") })
		if err := settled(ctx, loop, func() bool { return len(a.publishedValues()["publisher"]) == 0 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("count") })
		return settled(ctx, loop, func() bool { return len(a.publishedValues()["init.lua"]["draws"].Data) > 0 })
	})
	if draws, err := strconv.Atoi(string(a.publishedValues()["init.lua"]["draws"].Data)); err != nil || draws == 0 || draws > 40 {
		t.Fatalf("the listener was called %d times: %v", draws, err)
	}
}
