package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/erdajt/wraith/internal/session"
)

// picksBlocks is a package that lists code blocks, reads one and hears which row was opened.
const picksBlocks = `
local listed = {}
wraith.commands.create("pick", function(ctx)
	wraith.blocks.list({}, function(got)
		local rows = {}
		listed = got.data.result.items
		for _, b in ipairs(listed) do
			assert(b.text == nil)
			rows[#rows + 1] = tostring(b.number) .. " " .. b.language .. " " .. b.first .. " " .. b.lines .. " " .. tostring(b.selected)
		end
		wraith.notify(table.concat(rows, "|"))
	end)
end, "list code blocks", { leader = "b" })
wraith.commands.create("take", function(ctx)
	wraith.blocks.get({ id = listed[tonumber(ctx.argument)].id }, function(got)
		wraith.notify(got.data.ok and #got.data.result.text .. got.data.result.text:sub(-5) or got.data.error.code)
	end)
end, "read a code block", { arguments = true })
wraith.events.on("row_opened", function(ctx)
	if not ctx.data.block then return wraith.notify("opened answer " .. ctx.data.message) end
	wraith.blocks.get({ id = ctx.data.block }, function(got) wraith.notify("opened " .. got.data.result.text) end)
end)`

// TestAPackageActsOnTheCodeBlocksOfAnswers however long they are, while one is still being written, and not once it
// changed. enter on a row is the package's too.
func TestAPackageActsOnTheCodeBlocksOfAnswers(t *testing.T) {
	a := pluginFixture(t, picksBlocks)
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	long := strings.Repeat("echo a long command\n", 10000)
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "```sh\nmine\n```"},
		{Role: "assistant", Content: "first\n```sh\n" + long + "true\n```\nthen\n```json\n{}\n```"},
		{Role: "user", Content: "more"},
	}
	a.selected = 1
	a.busy, a.partial = true, session.Message{Role: "assistant", Content: "and\n```zsh\npwd\n```\nand\n```sh\nnot closed"}
	says := func(text string) {
		t.Helper()
		plays(t, a, nil, text, func() bool { return a.notice == text })
	}

	a.focus = "chat"
	a.key(key(" "))
	if !strings.Contains(ansi.Strip(a.View()), "pick") {
		t.Fatalf("the leader's page does not name the package's key:\n%s", ansi.Strip(a.View()))
	}
	plays(t, a, a.key(key("b")), "the list", func() bool { return strings.HasPrefix(a.notice, "1 sh") })
	says("1 sh echo a long command 10001 true|nil json {} 1 true|2 zsh pwd 1 false")
	plays(t, a, a.runCommand("take 1"), "the text", func() bool { return a.notice == "200005true " })

	a.Session.Messages[1].Content = strings.Replace(a.Session.Messages[1].Content, "{}", "[]", 1)
	plays(t, a, a.runCommand("take 2"), "the refusal", func() bool { return a.notice == "not_found" })

	for row, line := range a.transcript(a.chatWidth()) {
		if line.Message == 1 && line.Block == 1 {
			a.chatCursor = row
		}
	}
	plays(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}), "the block", func() bool { return strings.HasPrefix(a.notice, "opened []") })
	a.chatCursor = 3
	for row, line := range a.transcript(a.chatWidth()) {
		if line.Message == 1 && line.Block < 0 {
			a.chatCursor = row
			break
		}
	}
	plays(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}), "the answer", func() bool { return a.notice == "opened answer 1" })
}

// TestACodeBlockOpensWithoutAnyPackage as text to read.
func TestACodeBlockOpensWithoutAnyPackage(t *testing.T) {
	a := fixture(t)
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "first\n```sh\necho hi\n```"}}
	a.focus = "chat"
	for row, line := range a.transcript(a.chatWidth()) {
		if line.Block == 0 {
			a.chatCursor = row
		}
	}
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup == nil || a.popup.Kind != "block-preview" || !strings.Contains(ansi.Strip(a.View()), "echo hi") {
		t.Fatalf("%+v, %q", a.popup, a.notice)
	}
}
