package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	inks "image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// statuslineApp attaches the distributed status line to an isolated ui fixture.
func statuslineApp(t *testing.T, options string, before ...string) *App {
	t.Helper()
	return statuslineFixture(t, strings.Join(before, "\n")+`
wraith.plugins.load("wraith.statusline", `+options+`, { name = "statusline" })`)
}

// statuslineFixture evaluates configuration against the selected real package checkout.
func statuslineFixture(t *testing.T, source string) *App {
	t.Helper()
	directory := os.Getenv("WRAITH_STATUSLINE_SOURCE")
	if directory == "" {
		selected, err := distribution.Prepare(t.Context(), "statusline", t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		directory = selected.Path
	}
	a := pluginFixture(t, source, plugin.PackageRoot{Directory: directory, Namespaces: []string{"wraith.statusline"}}, shippedRoot(t, "approval", "WRAITH_APPROVAL_SOURCE", "wraith.approval"))
	a.width, a.height = 120, 40
	return a
}

const manual = `wraith.plugins.load("wraith.approval", { mode = "manual" }, { name = "approval" })`

// starts runs the workspace until the package that says who decides has published its mode and no callback is out, so
// that nothing drawn is lost when it stops.
func starts(t *testing.T, a *App) {
	t.Helper()
	runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		calls, still := a.pluginOrder, 0
		return settled(ctx, loop, func() bool {
			if still++; a.pluginOrder != calls || a.publishedValues()["approval"]["mode"].Text == "" {
				calls, still = a.pluginOrder, 0
			}
			return still > 10
		})
	})
	a.statusSeen = ""
}

// told lets the workspace take a step, so extensions are told what has changed in its status.
func told(t *testing.T, a *App) {
	t.Helper()
	_, cmd := a.Update(nil)
	applyPluginEvents(t, a, cmd)
}

// footer is the status line below the prompt.
func footer(a *App) string {
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	return strings.TrimRight(rows[a.geometry().footerRow], " ")
}

func TestPromptBorderToggleKeepsDraftAboveStatusline(t *testing.T) {
	a := statuslineApp(t, `{ separators = "plain" }`, `
wraith.commands.create("frame", function(ctx)
	wraith.config.set("appearance.prompt_border", ctx.argument == "on")
end)`)
	a.width, a.height = 100, 30
	a.Session.Model, a.Session.Provider = a.Config.Model, a.Config.Provider
	a.Prompt.Set("draft 界é")
	position := a.Prompt.Pos
	told(t, a)
	for _, mode := range []string{"off", "on"} {
		applyPluginEvents(t, a, a.runCommand("frame "+mode))
		rows := strings.Split(ansi.Strip(a.View()), "\n")
		if !strings.Contains(rows[29], "INSERT") || a.Prompt.String() != "draft 界é" || a.Prompt.Pos != position {
			t.Fatalf("border toggle changed draft or footer: %q", rows[26:])
		}
		if mode == "on" {
			if rows[26] != strings.Repeat("─", a.width) || !strings.HasPrefix(rows[27], " draft 界é") || !strings.HasSuffix(rows[27], " ") || rows[28] != rows[26] {
				t.Fatalf("prompt rules misplaced: %q", rows[26:])
			}
		} else if !strings.HasPrefix(rows[28], "draft 界é") {
			t.Fatalf("borderless prompt misplaced: %q", rows[28:])
		}
	}
}

// TestTheStatusLineSaysWhatTheWorkspaceIsDoing draws the line from the status the host gives, keeps it current
// as the mode and the context change, and fits a narrow screen by letting go what matters least.
func TestTheStatusLineSaysWhatTheWorkspaceIsDoing(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := statuslineApp(t, `{ separators = "plain" }`, manual)
	a.Directory = t.TempDir()
	starts(t, a)
	told(t, a)
	line := footer(a)
	if rows := strings.Split(ansi.Strip(a.View()), "\n"); !strings.Contains(rows[a.geometry().commandRow], "/help help") {
		t.Fatalf("the row of keys of a user who wants tips is not above the line: %q", rows[a.geometry().commandRow])
	}
	for _, part := range []string{" INSERT  \ue0a0 [No Name]", "MANUAL", "◉ ", "test-model", "% left"} {
		if !strings.Contains(line, part) {
			t.Fatalf("the line does not say %q: %q · %q", part, line, a.notice)
		}
	}
	if strings.Index(line, "INSERT") > strings.Index(line, "MANUAL") || strings.Index(line, "MANUAL") > strings.Index(line, "% left") {
		t.Fatalf("the sections are out of order: %q", line)
	}

	tone := func() string {
		rows := strings.Split(a.View(), "\n")
		before, _, _ := strings.Cut(rows[a.geometry().footerRow], a.modeName()[:4])
		return before
	}
	insert := tone()
	a.focus = "chat"
	told(t, a)
	if line = footer(a); !strings.Contains(line, " NORMAL ") {
		t.Fatalf("the line did not follow the mode: %q", line)
	}
	normal := tone()
	a.searchMode, a.command = true, "x"
	told(t, a)
	if line = footer(a); !strings.Contains(line, " COMMAND ") || tone() == normal || tone() == insert {
		t.Fatalf("command mode has no name or colour of its own: %q", line)
	}
	a.searchMode = false

	a.width = 50
	told(t, a)
	if line = footer(a); ansi.StringWidth(line) > 50 || !strings.Contains(line, " NORMAL ") || !strings.Contains(line, "% left") || !strings.Contains(line, "MANUAL") || strings.Contains(line, "[No Name]") {
		t.Fatalf("a narrow screen did not keep the modes and the context and drop the rest: %q", line)
	}
}

// TestTheStatusLineCountsTheAgents at work of all there are, and names the one on screen in the header.
func TestTheStatusLineCountsTheAgents(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := agentsApp(t, "{}", `wraith.plugins.load("wraith.statusline", { separators = "plain" }, { name = "statusline" })`, shippedRoot(t, "statusline", "WRAITH_STATUSLINE_SOURCE", "wraith.statusline"))
	crewing(t, a, func(c crewed) {
		c.calls("agent", `{"description":"scout","prompt":"take your time"}`)
		c.until("one works", func() bool { return strings.Contains(footer(a), "agents 1/1") })
		scout := c.agent("scout").ID
		c.loop(func() tea.Cmd { return a.watch(scout) })
		c.until("the header names it", func() bool {
			header, _, _ := strings.Cut(ansi.Strip(a.View()), "\n")
			return strings.Contains(header, "● scout")
		})
		c.loop(func() tea.Cmd { return a.watch("") })
		c.calls("agent_stop", `{"to":"scout"}`)
		c.until("none works", func() bool { return strings.Contains(footer(a), "agents 0/1") })
	})
}

// TestTheStatusLineNamesTheBranch of the directory commands run in, from any folder below the repository, of a worktree
// whose repository is elsewhere, and of one that changes while it is on screen.
func TestTheStatusLineNamesTheBranch(t *testing.T) {
	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("on/.git/HEAD", "ref: refs/heads/feat/recon\n")
	write("on/deep/er/file", "")
	write("on/broken/.git", "not a pointer\n")
	write("on/empty/.git/config", "")
	write("detached/.git/HEAD", "0123456789abcdef0123456789abcdef01234567\n")
	write("store/worktrees/tree/HEAD", "ref: refs/heads/hotfix\n")
	write("tree/.git", "gitdir: ../store/worktrees/tree\n")
	write("odd/.git/HEAD", "ref: refs/heads/a\x1b[31mb\n")
	write("table/.git/HEAD", "ref: refs/heads/.invalid\n")
	if err := os.MkdirAll(filepath.Join(root, "linked"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "on", ".git"), filepath.Join(root, "linked", ".git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)

	for directory, want := range map[string]string{
		"on": "feat/recon", "on/deep/er/": "feat/recon", "on/broken": "feat/recon", "on/empty": "feat/recon", "linked": "feat/recon", "detached": "0123456",
		"tree": "hotfix", "odd": "a[31mb", "table": "[No Name]", "store/worktrees": "[No Name]", "gone": "[No Name]",
	} {
		options := `{ separators = "plain", logos = false }`
		if directory == "detached" {
			options = `{ separators = "plain", sections = { b = { function(status) return "\238\130\160 " .. status.branch end } } }`
		}
		a := statuslineApp(t, options)
		a.Config.Terminal.Directory = "~/" + directory
		if directory == "on" {
			a.Config.Terminal.Directory, a.Directory = "", filepath.Join(root, directory)
		}
		runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			err := settled(ctx, loop, func() bool { return a.geometry().footerRow >= 0 && strings.Contains(footer(a), " \ue0a0 "+want+" ") })
			if err != nil {
				t.Errorf("%s is not on %q: %q", directory, want, footer(a))
			}
			if directory != "tree" || err != nil {
				return err
			}
			write("store/worktrees/tree/HEAD", "ref: refs/heads/next\n")
			return settled(ctx, loop, func() bool { return strings.Contains(footer(a), " \ue0a0 next ") })
		})
	}
}

// TestTheLatestPromptIsASettingOfThePackage changed while the assistant works, and given in init.lua.
func TestTheLatestPromptIsASettingOfThePackage(t *testing.T) {
	const saved = `wraith.config.setup({ packages = { statusline = { latest_prompt = %s } } })`
	statuslineFixture(t, fmt.Sprintf(saved, `"no"`)+`
local loaded, why = pcall(wraith.plugins.load, "wraith.statusline", {}, { name = "statusline" })
assert(not loaded and tostring(why):find("packages.statusline.latest_prompt must be true or false", 1, true), why)`)

	for _, tt := range []struct {
		options, chosen string
		first           bool
	}{
		{`{ latest_prompt = { label = "> " } }`, "true", true}, {`{ latest_prompt = { label = "> " } }`, "false", false},
		{`{ latest_prompt = false }`, "true", false}, {`{}`, "true", true},
	} {
		options, first := tt.options, tt.first
		a := statuslineApp(t, options, fmt.Sprintf(saved, tt.chosen))
		a.busy, a.agentStopped = true, false
		a.Session.Messages = []session.Message{{Role: "user", Content: "keep working"}}
		shows := func() bool { region, _ := a.surfaceRegion("context"); return len(region.Lines) == 1 }
		runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool { _, drawn := a.surfaceRegion("footer"); return drawn && shows() == first }); err != nil {
				return fmt.Errorf("%s: %w", options, err)
			}
			time.Sleep(1100 * time.Millisecond)
			loop(func() tea.Cmd { return a.runCommand(fmt.Sprintf("set packages.statusline.latest_prompt %t", !first)) })
			return settled(ctx, loop, func() bool { return shows() != first })
		})
	}
}

// TestTheStatusLineDrawsTheProvidersLogo places the provider's mark as a picture where the terminal draws
// pictures, painted in one colour that is not the brand's own, and takes the sections and components the user names.
func TestTheStatusLineDrawsTheProvidersLogo(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "1")
	a := statuslineApp(t, `{ sections = { a = { "mode" }, b = {}, c = {}, x = {}, y = { "provider" }, z = { function(status) return "w" .. status.width end } } }`)
	told(t, a)
	images := a.plugins.Surfaces().Images()
	if len(images) != 1 || images[0].Columns != 2 || images[0].Rows != 1 {
		t.Fatalf("the provider's logo was not placed as a picture of two cells: %+v · %q", images, a.notice)
	}
	raw, _ := base64.StdEncoding.DecodeString(images[0].Data)
	picture, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("the painted logo is not a picture a terminal can read: %v", err)
	}
	painted := map[string]bool{}
	for _, ink := range picture.(*image.Paletted).Palette {
		plain := inks.NRGBAModel.Convert(ink).(inks.NRGBA)
		painted[fmt.Sprintf("#%02x%02x%02x", plain.R, plain.G, plain.B)] = true
	}
	if len(painted) != 1 || painted["#a8adb4"] {
		t.Fatalf("the logo is not painted in one colour worked out from the theme: %v", painted)
	}
	if screen := a.View(); !strings.Contains(screen, images[0].Lines()[0]) || !strings.Contains(ansi.Strip(screen), " w120 ") {
		t.Fatalf("the logo's cells or the user's own component are not on the line: %q", footer(a))
	}
	if line := footer(a); strings.Contains(line, "manual") || strings.Contains(line, "% left") {
		t.Fatalf("a section the user emptied is still drawn: %q", line)
	}
}

// TestTheStatusLineSitsBelowThePromptAndReadsOnAnyBackground draws the line below the prompt, the title in the header
// and dark text on colour.
func TestTheStatusLineSitsBelowThePromptAndReadsOnAnyBackground(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := statuslineApp(t, `{ separators = "plain" }`)
	a.Config.Tips, a.Config.Theme, a.Config.Thinking = false, "catppuccin-mocha", "high"
	a.Config.Appearance.Background = "inherit"
	told(t, a)
	rows := strings.Split(a.View(), "\n")
	if plain := ansi.Strip(rows[a.geometry().footerRow]); a.geometry().commandRow != -1 || a.geometry().footerRow != a.height-1 || a.geometry().prompt.y+a.geometry().prompt.height != a.height-1 || !strings.HasPrefix(plain, " INSERT ") || strings.Contains(strings.Join(rows[a.geometry().chromeTop:], ""), a.Session.ID[:8]) {
		t.Fatalf("the line is not below the prompt, or the title is still beside it: %q", plain)
	}
	first := strings.TrimRight(ansi.Strip(rows[0]), " ")
	if !strings.Contains(first, a.Session.Title) || strings.Contains(first, a.Session.Model) || strings.Contains(first, a.Session.ID[:8]) || strings.Contains(first, "INSERT") {
		t.Fatalf("statusline did not own the compact header: %q", first)
	}
	if !strings.Contains(rows[a.geometry().footerRow], "38;2;30;30;46;48;2;203;166;247;1mINSERT") {
		t.Fatalf("the mode is not dark text on the accent: %q", rows[a.geometry().footerRow])
	}
	a.Config.Appearance.Background = "theme"
	told(t, a)
	if row := strings.Split(a.View(), "\n")[a.geometry().footerRow]; strings.Count(row, "48;2;") <= strings.Count(rows[a.geometry().footerRow], "48;2;") {
		t.Fatalf("the line is not a bar across the row where the theme draws its background: %q", row)
	}
	a.Session.Title = "fix this:\npanic"
	told(t, a)
	if first := ansi.Strip(strings.Split(a.View(), "\n")[0]); !strings.Contains(first, "fix this: panic") {
		t.Fatalf("a title of two lines is not in the header: %q", first)
	}
}

// level is the colour the thinking level is drawn in on the line.
func level(a *App) string {
	row := strings.Split(a.View(), "\n")[a.geometry().footerRow]
	end := strings.Index(row, "mhigh")
	if end < 0 {
		return ""
	}
	return row[strings.LastIndex(row[:end], "38;2;"):end]
}

// TestTheStatusLineTakesItsColoursFromTheTheme draws arrows between the sections and gives a level a colour
// that changes with the theme: as strong as the theme's own, and none of wraith's fixed ones.
func TestTheStatusLineTakesItsColoursFromTheTheme(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := statuslineApp(t, `{}`)
	a.Config.Theme, a.Config.Thinking = "catppuccin-mocha", "high"
	told(t, a)
	if line := footer(a); !strings.Contains(line, " INSERT \ue0b0") || !strings.Contains(line, "\ue0b2 ") {
		t.Fatalf("no arrows stand between the sections: %q", line)
	}
	vivid := level(a)
	a.Config.Theme = "everforest"
	told(t, a)
	soft := level(a)
	a.Config.Theme = "mono"
	told(t, a)
	grey := level(a)
	if vivid == "" || vivid == soft || soft == grey || strings.Contains(vivid+soft+grey, "249;226;175") {
		t.Fatalf("the level's colour does not follow the theme: %q %q %q", vivid, soft, grey)
	}
	var r, g, b int
	if fmt.Sscanf(grey, "38;2;%d;%d;%d", &r, &g, &b); r != g || g != b {
		t.Fatalf("a theme of greys was given a colour: %q", grey)
	}
}

// TestTheStatusLineNamesAModelInBrief leaves the publisher, the file format and the quantisation out of a long id.
func TestTheStatusLineNamesAModelInBrief(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := statuslineApp(t, `{ separators = "plain" }`)
	a.Session.Model = "hf.co/filvyb/Qwen3.5-9B-heretic-v2-GGUF:Q5_K_M"
	told(t, a)
	if line := footer(a); !strings.Contains(line, " Qwen3.5-9B-heretic-v2 ") || strings.Contains(line, "hf.co") || strings.Contains(line, "GGUF") {
		t.Fatalf("the model is not named by what tells it apart: %q", line)
	}
	statuslineFixture(t, `local line = require("wraith.statusline").frame({ provider_kind = "chatgpt", provider = "work", model = "gpt-5" })
assert(line[1]:find("⬡ work", 1, true), line[1])`)

	a = statuslineApp(t, `{ separators = "plain" }`, `
wraith.commands.create("elsewhere", function(ctx) require("wraith.statusline").frame(ctx.status, { separators = "powerline" }) wraith.notify("asked") end)`)
	told(t, a)
	before := footer(a)
	runWorkspace(t, a, a.runCommand("elsewhere"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.notice == "asked" })
	})
	told(t, a)
	if line := footer(a); line != before {
		t.Fatalf("a frame for another package changed the line:\n%s\n%s", before, line)
	}
}

// TestTheStatusLineLeavesTheHeaderToWraithWhenAsked keeps the header as wraith draws it for a user who turns the
// corner off, and for one who puts the line in the top row.
func TestTheStatusLineLeavesTheHeaderToWraithWhenAsked(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := statuslineApp(t, `{ corner = false }`, manual)
	starts(t, a)
	told(t, a)
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	if !strings.Contains(rows[0], "INSERT") || !strings.Contains(rows[0], "MANUAL") || !strings.Contains(rows[0], a.Session.Model) {
		t.Fatalf("the header is not wraith's own:\n%q\n%q", rows[0], rows[1])
	}
	a = statuslineApp(t, `{ corner = { "id", function(status) return "width " .. status.width, { foreground = "warn" } end } }`)
	told(t, a)
	rows = strings.Split(ansi.Strip(a.View()), "\n")
	if !strings.Contains(rows[0], a.Session.ID[:8]) || !strings.Contains(rows[0], fmt.Sprintf("width %d", a.width)) {
		t.Fatalf("the compact header did not preserve both explicit components:\n%q\n%q", rows[0], rows[1])
	}
}

// TestTheStatusLineTakesAProvidersColoursAndASectionsOwn colours a level by the provider that names it, gives a level
// no colour is named for the accent, and draws a section in the colours the user gave it.
func TestTheStatusLineTakesAProvidersColoursAndASectionsOwn(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := statuslineApp(t, `{ separators = "plain", providers = { ollama = { high = "#010203" } }, styles = { b = { foreground = "#040506", background = "#070809" } } }`)
	a.Config.Theme, a.Config.Thinking, a.Config.Appearance.Background = "catppuccin-mocha", "high", "inherit"
	told(t, a)
	row := strings.Split(a.View(), "\n")[a.geometry().footerRow]
	if !strings.Contains(row, "38;2;1;2;3;1mhigh") {
		t.Fatalf("the level is not in the provider's own colour: %q", row)
	}
	if !strings.Contains(row, "38;2;4;5;6;48;2;7;8;9") {
		t.Fatalf("the section is not in the colours given: %q", row)
	}
	a.Config.Thinking = "medium"
	told(t, a)
	if row = strings.Split(a.View(), "\n")[a.geometry().footerRow]; !strings.Contains(row, "38;2;203;166;247;1mmedium") {
		t.Fatalf("a level the provider names no colour for lost the colour of the level: %q", row)
	}
}

// TestTheStatusLineDrawsWhatIsSoNow on a slow machine as well, and when an event of before is only drawn by now.
func TestTheStatusLineDrawsWhatIsSoNow(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := statuslineApp(t, `{ separators = "plain" }`, slowly("regions.set"), manual)
	starts(t, a)
	runWorkspace(t, a, a.runCommand("slowly"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd { return a.runCommand("mode auto") })
		return settled(ctx, loop, func() bool { return strings.Contains(footer(a), "AUTO") })
	})

	heard := func(event string) pluginScheduledMsg {
		return a.applyPluginResult(a.callPluginData("", event, "", map[string]any{"changed": []string{}, "chosen": []string{}}, nil)().(pluginResultMsg))().(pluginScheduledMsg)
	}
	old := heard("config_changed")
	a.Session.Model = "another-model"
	applyPluginEvents(t, a, func() tea.Msg { return heard("status_changed") })
	applyPluginEvents(t, a, func() tea.Msg { return old })
	if line := footer(a); !strings.Contains(line, "another-model") {
		t.Fatalf("an old status was drawn last: %q", line)
	}
}
