package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

// riftLoop runs commands beside the test, as the real event loop does, so shell output arrives when it is ready.
type riftLoop struct {
	t     *testing.T
	a     *App
	inbox chan tea.Msg
	root  plugin.PackageRoot
}

// hands is a package that has a command for the shells, as rune does with one the user edited.
const hands = `
wraith.commands.create("hand", function(ctx)
	wraith.events.emit("rift.stage", { text = (ctx.argument:gsub("LONG", ("x"):rep(70000))), language = "sh" })
end, "stage a command", { arguments = true })
wraith.events.on("tasks.output", function(ctx) wraith.prompt.set("output of " .. ctx.data.id) end)`

// riftApp attaches the distributed terminal package to an isolated ui fixture with a plain shell.
func riftApp(t *testing.T, options string) *riftLoop {
	t.Helper()
	root := shippedRoot(t, "rift", "WRAITH_RIFT_SOURCE", "rift")
	a := pluginFixture(t, `wraith.plugins.load("rift", `+options+`)`+hands+slowly("keymap.release", "fs.mkdir"), root)
	a.width, a.height = 120, 40
	a.Config.Shell, a.Config.Clipboard = []string{"/bin/sh"}, nil
	t.Cleanup(func() { a.Close() })
	l := loopOver(t, a)
	l.root = root
	return l
}

// loopOver delivers an app's commands and timers back to it, as the program does.
func loopOver(t *testing.T, a *App) *riftLoop {
	l := &riftLoop{t: t, a: a, inbox: make(chan tea.Msg, 256)}
	l.run(a.watchPluginResources(a.plugins))
	l.run(a.watchPluginInvocations(a.plugins))
	return l
}

func (l *riftLoop) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		select {
		case l.inbox <- cmd():
		case <-l.a.done:
		}
	}()
}

func (l *riftLoop) step(msg tea.Msg) {
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, cmd := range batch {
			l.run(cmd)
		}
		return
	}
	if value := reflect.ValueOf(msg); value.Kind() == reflect.Slice && value.Type().Elem() == reflect.TypeOf(tea.Cmd(nil)) {
		for i := range value.Len() {
			if cmd, _ := value.Index(i).Interface().(tea.Cmd); cmd != nil {
				l.step(cmd())
			}
		}
		return
	}
	_, cmd := l.a.Update(msg)
	l.run(cmd)
}

func (l *riftLoop) until(what string, done func() bool) {
	l.t.Helper()
	deadline := time.After(5 * time.Second)
	for !done() {
		select {
		case msg := <-l.inbox:
			if _, ticks := msg.(tick); !ticks {
				l.step(msg)
			}
		case now := <-time.After(10 * time.Millisecond):
			l.step(tick(now))
		case <-deadline:
			l.t.Fatalf("timed out waiting for %s: %q\n%s", what, l.a.notice, ansi.Strip(l.a.View()))
		}
	}
}

func (l *riftLoop) keys(text string) {
	for _, r := range text {
		l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func (l *riftLoop) shell() *pane {
	_, p := l.a.shell()
	return p
}

// any is the shell there is, also while it is hidden.
func (l *riftLoop) any() (id string, p *pane) {
	for id, p = range l.a.shells {
	}
	return id, p
}

// TestRiftOwnsTheShellsAndTheirNormalMode drives the scratch shell: typing, normal mode, hiding, restarts and staging.
func TestRiftOwnsTheShellsAndTheirNormalMode(t *testing.T) {
	l := riftApp(t, `{ restart = { delay = 50 } }`)
	a := l.a
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true}
	escape := tea.KeyMsg{Type: tea.KeyEsc}

	l.step(toggle)
	l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	shell := l.shell()
	if a.inputMode() != "terminal" || !strings.Contains(ansi.Strip(a.View()), "scratch shell · esc esc normal · alt+e toggle") {
		t.Fatalf("the shell does not have the keys under its name: %s", a.inputMode())
	}
	for _, place := range a.windowPlaces() {
		if a.overScreen(place.id) && (place.height != 24 || place.y != 8 || place.width != 84) {
			t.Fatalf("the scratch shell is not six tenths of the whole screen, in its middle: %+v", place)
		}
	}
	if rows := strings.Split(ansi.Strip(a.View()), "\n"); !a.overScreen(a.windowID) || !strings.Contains(rows[31], "╰") {
		t.Fatalf("the scratch shell lost its screen-relative bottom edge: %q", rows[31])
	}
	l.keys("printf 'ma''rk\\n'")
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the program's output", func() bool { return strings.Contains(terminalText(shell.Screen), "\nmark") })

	l.step(escape)
	if l.shell() == nil {
		t.Fatal("one escape left the shell")
	}
	l.step(escape)
	l.until("normal mode", func() bool { return a.inputMode() == "buffer.normal" })
	text := a.inputReader().Buffer.String()
	if !strings.Contains(text, "\nmark") || !strings.Contains(ansi.Strip(a.View()), "scratch shell · normal") {
		t.Fatalf("normal mode does not show what the shell printed: %q", text)
	}
	for _, named := range []tea.KeyType{tea.KeyUp, tea.KeyLeft, tea.KeyDown, tea.KeyRight} {
		l.step(tea.KeyMsg{Type: named})
	}
	l.keys("ggyy")
	if a.inputReader().Buffer.String() != text || len(a.Prompt.Register) == 0 {
		t.Fatalf("normal mode changed the text or did not yank: %q", a.inputReader().Buffer.String())
	}
	l.keys("Gi")
	l.until("the live shell again", func() bool { return l.shell() == shell })

	l.step(toggle)
	l.until("the shell to hide", func() bool { return l.shell() == nil && len(a.plugins.Surfaces().Index().Windows) == 0 })
	if len(a.shells) != 1 || shell.Err != "" || a.focus != "prompt" {
		t.Fatalf("hiding the shell ended it or left the keys in %s", a.focus)
	}
	l.step(toggle)
	l.until("the same shell", func() bool { return l.shell() == shell })
	if !strings.Contains(terminalText(shell.Screen), "\nmark") {
		t.Fatal("the shell shown again lost what it had printed")
	}

	l.keys("exit")
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("a restarted shell", func() bool {
		return l.shell() != nil && l.shell() != shell && l.shell().PTY != nil && l.shell().Err == ""
	})
	l.keys("exit")
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("a shell restarted again", func() bool {
		return l.shell() != nil && l.shell().Restarts == 2 && l.shell().PTY != nil && l.shell().Err == ""
	})

	l.step(toggle)
	l.until("the shell to hide again", func() bool { return l.shell() == nil })
	l.run(a.runCommand("hand printf staged"))
	l.until("the staged command in a shown shell", func() bool { return l.shell() == nil && strings.Contains(ansi.Strip(a.View()), "printf staged") })
	if text := ansi.Strip(a.View()); !strings.Contains(text, "enter inserts · r runs · e edits · esc drops") || !strings.Contains(a.notice, "cannot tell whether its line is empty") {
		t.Fatalf("%q\n%s", a.notice, text)
	}
}

// TestRiftSideShellSharesTheBodyWithTheConversation checks the side shell is a split the focus and window keys work
// around.
func TestRiftSideShellSharesTheBodyWithTheConversation(t *testing.T) {
	l := riftApp(t, `{}`)
	a := l.a
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}, Alt: true})
	l.until("the side shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	shell := l.shell()
	if view := ansi.Strip(a.View()); !strings.Contains(strings.Split(view, "\n")[0], "TERMINAL") || !strings.Contains(view, "side shell") || strings.Contains(view, "conversation window") {
		t.Fatalf("the header lost terminal mode, or the pane lost its shell title:\n%s", view)
	}
	width := shell.Screen.Width
	l.step(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	l.step(tea.KeyMsg{Type: tea.KeyTab})
	if a.inputMode() != "chat.normal" || l.shell() != nil {
		t.Fatalf("the focus key did not reach the conversation: %s", a.inputMode())
	}
	l.step(tea.KeyMsg{Type: tea.KeyCtrlW})
	l.keys(">")
	a.View()
	if shell.Screen.Width >= width {
		t.Fatalf("growing the conversation left the shell %d columns of %d", shell.Screen.Width, width)
	}
	l.step(tea.KeyMsg{Type: tea.KeyCtrlW})
	l.keys("l")
	if l.shell() != shell {
		t.Fatal("a window key did not enter the shell")
	}
}

// TestRiftShellOutlivesAReload keeps a shell's program and what it printed when init.lua is loaded again.
func TestRiftShellOutlivesAReload(t *testing.T) {
	l := riftApp(t, `{}`)
	a := l.a
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true}
	l.step(toggle)
	l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	shell := l.shell()
	l.keys("printf 'ke''pt\\n'; sleep 0.3; printf 'la''ter\\n'")
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the first line", func() bool { return strings.Contains(terminalText(shell.Screen), "\nkept") })
	l.step(toggle)
	l.until("the shell to hide", func() bool { return l.shell() == nil })

	before := a.plugins
	l.reload()
	if a.plugins == before || len(a.shells) != 0 || len(a.adrift) != 1 {
		t.Fatalf("the reload did not set the shell adrift: %d shells, %d adrift, %q", len(a.shells), len(a.adrift), a.notice)
	}
	l.until("output printed while no buffer shows the shell", func() bool { return strings.Contains(terminalText(shell.Screen), "\nlater") })
	l.step(toggle)
	l.until("the same shell under the new runtime", func() bool { return l.shell() == shell })
	if len(a.adrift) != 0 || !strings.Contains(terminalText(shell.Screen), "\nkept") {
		t.Fatal("the adopted shell lost what it had printed")
	}
	l.keys("printf 'aft''er\\n'")
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the adopted shell to answer", func() bool { return strings.Contains(terminalText(shell.Screen), "\nafter") })
}

// TestRiftSharesTheSelectionAndTakesTwoEscapesReadAsOne selects a line of a shell's text and shares only that.
func TestRiftSharesTheSelectionAndTakesTwoEscapesReadAsOne(t *testing.T) {
	l := riftApp(t, `{}`)
	a := l.a
	sent := modelCalls(a, func(string) string { return "read" })
	a.agentStopped = true
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	shell := l.shell()
	l.keys("printf 'ma''rk\\n'")
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the program's output", func() bool { return strings.Contains(terminalText(shell.Screen), "\nmark") })

	l.step(tea.KeyMsg{Type: tea.KeyEsc, Alt: true})
	l.until("normal mode from two escapes read at once", func() bool { return a.inputMode() == "buffer.normal" })
	l.keys("Gkv")
	l.step(tea.KeyMsg{Type: tea.KeyCtrlG})
	l.until("the answer to the shared selection", func() bool { return !a.busy && len(a.Session.Messages) == 2 })
	if shared := a.Session.Messages[0].Content; !strings.HasSuffix(shared, "are unknown):\nm") {
		t.Fatalf("the share is not the selected line: %q", shared)
	}
	if seen := drained(sent); len(seen) != 1 || a.focus != "prompt" || l.shell() != nil {
		t.Fatalf("%d requests, the keys are in %s", len(seen), a.focus)
	}

	back := func() {
		t.Helper()
		l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
		l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
		l.until("the keys in the shell", func() bool { return l.shell() != nil })
		l.step(tea.KeyMsg{Type: tea.KeyEsc, Alt: true})
		l.until("normal mode again", func() bool { return a.inputMode() == "buffer.normal" })
	}
	back()
	l.step(tea.KeyMsg{Type: tea.KeyCtrlG})
	l.until("the answer to all of it", func() bool { return !a.busy && len(holding(a.Session, "\nmark")) == 1 })
	l.run(a.runCommand("set packages.rift.share true"))
	l.until("the setting", func() bool { return a.Config.Packages["rift"]["share"] == true })

	back()
	l.keys("Gkv")
	l.step(tea.KeyMsg{Type: tea.KeyCtrlG})
	l.until("the answer to the second selection", func() bool { return !a.busy && len(a.Session.Messages) == 6 })
	l.run(prompt(a, "go on")())
	l.until("the next answer", func() bool { return !a.busy && len(a.Session.Messages) == 8 })
	if len(holding(a.Session, "\nmark")) != 1 {
		t.Fatal("what was shared was given again")
	}
}

// TestRiftStopsRestartingAShellThatKeepsEndingHoweverLongItWaits holds the limit when the delay is longer than the
// window it counts in.
func TestRiftStopsRestartingAShellThatKeepsEndingHoweverLongItWaits(t *testing.T) {
	l := riftApp(t, `{ command = { "/bin/sh", "-c", "exit 0" }, restart = { limit = 1, delay = 3000 } }`)
	a := l.a
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("the shell to be left stopped", func() bool { return strings.Contains(a.notice, "scratch shell stopped") })
	if _, shell := a.shell(); shell == nil || shell.Restarts != 1 {
		t.Fatalf("the shell was not restarted once: %+v", shell)
	}
}

// TestRiftWithoutShellsSaysSo answers its commands when both shells are turned off.
func TestRiftWithoutShellsSaysSo(t *testing.T) {
	l := riftApp(t, `{ scratch = false, side = false }`)
	l.run(l.a.runCommand("terminal"))
	l.until("the answer", func() bool { return strings.Contains(l.a.notice, "rift has no shell to show") })
}

// reload starts the packages anew, as /reload does.
func (l *riftLoop) reload() {
	l.t.Helper()
	a := l.a
	silent := a.Config.Providers[a.Config.Provider]
	silent.BaseURL = "http://127.0.0.1:1"
	a.Config.Providers[a.Config.Provider] = silent
	next, err := plugin.OpenWithOptions(l.t.Context(), a.Paths.Config, a.Config, PluginActions(), plugin.Options{Paths: a.Paths, Packages: []plugin.PackageRoot{l.root}})
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(next.Close)
	a.pluginSerial++
	l.step(pluginReloadMsg{Serial: a.pluginSerial, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config), Runtime: next})
	l.run(a.watchPluginResources(next))
	l.run(a.watchPluginInvocations(next))
}

// TestAStagedCommandWaitsForTheUser over a shell that cannot say whether its line is empty: it outlives a hidden shell
// and a reload, is run and inserted, and says so when a second one comes.
func TestAStagedCommandWaitsForTheUser(t *testing.T) {
	l := riftApp(t, `{}`)
	a := l.a
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true}
	shows := func(text string) func() bool {
		return func() bool { return l.shell() == nil && strings.Contains(ansi.Strip(a.View()), text) }
	}
	l.run(a.runCommand("hand echo fir''st"))
	l.until("the staged command", shows("echo fir''st"))
	l.run(a.runCommand("hand echo second"))
	l.until("the refusal", func() bool { return strings.Contains(a.notice, "an earlier command is still staged") })
	if strings.Contains(ansi.Strip(a.View()), "echo second") {
		t.Fatal("a second command took the place of the first")
	}

	l.step(toggle)
	l.until("both to hide", func() bool { return !strings.Contains(ansi.Strip(a.View()), "echo fir''st") })
	l.step(toggle)
	l.until("the command with its shell", shows("echo fir''st"))
	l.reload()
	l.until("a reload", func() bool { return !strings.Contains(ansi.Strip(a.View()), "echo fir''st") })
	l.step(toggle)
	l.until("the command after a reload", shows("echo fir''st"))

	l.keys("r")
	l.until("the job", func() bool { return len(a.jobs.Snapshot()) == 1 })
	if command := a.jobs.Snapshot()[0].Record.Command; command != "echo fir''st" {
		t.Fatalf("%q", command)
	}
	job := a.jobs.Snapshot()[0].Record.ID
	l.until("its output offered", func() bool { return a.Prompt.String() == "output of "+job })
	a.Prompt.Set("")

	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the command on the line", func() bool {
		return l.shell() != nil && strings.HasSuffix(strings.TrimSpace(terminalText(l.shell().Screen)), "echo fir''st")
	})
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("its output", func() bool { return strings.Contains(terminalText(l.shell().Screen), "\nfirst") })
	l.until("the inserted command to be forgotten", func() bool {
		left, _ := filepath.Glob(filepath.Join(a.Paths.Data, "rift", "*"))
		return len(left) == 0
	})
}

// TestAStagedCommandIsShownWhateverItHolds with marks for what a terminal would act on and long lines cut, so that it
// never keeps its shell from being shown.
func TestAStagedCommandIsShownWhateverItHolds(t *testing.T) {
	l := riftApp(t, `{}`)
	a := l.a
	private(a, "TARGET=private.example")
	a.popup = nil
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true}
	shown := func(text string) func() bool {
		return func() bool { return strings.Contains(ansi.Strip(a.View()), text) }
	}
	l.step(toggle)
	l.until("the shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	l.run(a.runCommand("hand printf '\x1b[31mred\x7f' LONG"))
	l.until("the marks", shown("printf '^[[31mred^?' xx"))
	l.until("the keys", func() bool { return a.inputMode() == "buffer.normal" })
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the refusal", func() bool { return strings.Contains(a.notice, "characters a terminal acts on") })

	l.reload()
	l.until("a reload", func() bool { return !shown("printf '^[")() })
	l.step(toggle)
	l.until("the command after a reload", shown("printf '^[[31mred^?' xx"))
	l.until("the keys again", func() bool { return a.inputMode() == "buffer.normal" })
	l.step(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	l.until("the prompt", func() bool { return a.focus == "prompt" })
	l.step(tea.KeyMsg{Type: tea.KeyTab})
	l.until("the command again", func() bool { return a.inputMode() == "buffer.normal" })

	l.step(tea.KeyMsg{Type: tea.KeyEsc})
	l.until("the shell alone", func() bool { return a.notice == "staged command dismissed" && l.shell() != nil })
	l.run(a.runCommand("slowly"))
	l.run(a.runCommand("hand echo wraith::TARGET"))
	l.until("the next command", shown("│echo wraith::TARGET"))
	l.until("the keys once more", func() bool { return a.inputMode() == "buffer.normal" })
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the value on the line", func() bool {
		return l.shell() != nil && strings.Contains(terminalText(l.shell().Screen), "echo private.example")
	})
}

// TestAShellBesideTheConversationClosesThePageOverIt opens a side shell while an extension's page floats: the page
// goes.
func TestAShellBesideTheConversationClosesThePageOverIt(t *testing.T) {
	a := pluginFixture(t, `wraith.plugins.load("rift", {})
wraith.commands.create("page", function()
	local page = wraith.buffers.create({ lines = { "a page" } })
	wraith.windows.open(page, { kind = "float", position = "center", width_ratio = 0.5, height_ratio = 0.5, focus = true })
end)`, shippedRoot(t, "rift", "WRAITH_RIFT_SOURCE", "rift"))
	a.width, a.height = 120, 40
	a.Config.Shell, a.Config.Clipboard = []string{"/bin/sh"}, nil
	t.Cleanup(func() { a.Close() })
	l := loopOver(t, a)
	applyPluginEvents(t, a, a.runCommand("page"))
	if len(a.plugins.Surfaces().Index().Windows) != 1 {
		t.Fatalf("the page is not open: %s", a.notice)
	}

	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}, Alt: true})
	l.until("the side shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	if windows := a.plugins.Surfaces().Index().Windows; len(windows) != 1 || windows[0].Kind != "split" {
		t.Fatalf("the page stays over the shell beside the conversation: %+v", windows)
	}
}

// TestAShellGetsTheKeysOfAMappingThatWasNotCompleted in the order they were typed, and none of one that was.
func TestAShellGetsTheKeysOfAMappingThatWasNotCompleted(t *testing.T) {
	l := riftApp(t, `{}`)
	a := l.a
	a.loading, a.Config.KeyTimeout = true, 60
	typed := filepath.Join(t.TempDir(), "typed")
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	shell := l.shell()
	runs := func(command string) {
		l.keys(command)
		l.step(tea.KeyMsg{Type: tea.KeyEnter})
	}
	got := func() string {
		data, _ := os.ReadFile(typed)
		return string(data)
	}

	runs("stty raw -echo; printf 'rea''dy'; cat > " + typed)
	l.until("a program that reads every key", func() bool { return strings.Contains(terminalText(shell.Screen), "ready") })
	escape := tea.KeyMsg{Type: tea.KeyEsc}
	l.step(escape)
	if len(shell.Held) != 1 || got() != "" {
		t.Fatalf("the first escape was not held back: %q", got())
	}
	l.keys("x")
	l.until("escape and x", func() bool { return got() == "\x1bx" })
	l.step(escape)
	l.until("a lone escape", func() bool { return got() == "\x1bx\x1b" })
	l.step(escape)
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("two words"), Paste: true})
	l.until("an escape before a paste", func() bool { return strings.HasPrefix(got(), "\x1bx\x1b\x1b") && strings.Contains(got(), "two words") })
	before := got()
	l.step(escape)
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("an escape before the shell is hidden", func() bool { return got() == before+"\x1b" && l.shell() == nil })

	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("the shell again", func() bool { return l.shell() == shell })
	before = got()
	l.step(escape)
	l.step(escape)
	l.until("normal mode", func() bool { return a.inputMode() == "buffer.normal" })
	l.keys("i")
	l.until("the shell after normal mode", func() bool { return l.shell() == shell })
	l.keys("y")
	l.until("only the key after it", func() bool { return got() == before+"y" })

	shell.Screen.Feed([]byte("\x1b[?1049h"))
	l.step(escape)
	if len(shell.Held) != 0 {
		t.Fatal("a program that draws the whole screen has to wait for its escape")
	}
}

// TestRiftGivesTheAssistantWhatChangedInItsShells with the next prompt and once only, without a private value. the
// setting holds as soon as it is on.
func TestRiftGivesTheAssistantWhatChangedInItsShells(t *testing.T) {
	l := riftApp(t, `{}`)
	a := l.a
	private(a, "TARGET=private.example")
	a.popup = nil
	sent := modelCalls(a, func(string) string { return "seen" })
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true}
	prints := func(command, output string) {
		t.Helper()
		l.step(toggle)
		l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
		shell := l.shell()
		l.keys(command)
		l.step(tea.KeyMsg{Type: tea.KeyEnter})
		l.until("its output", func() bool { return strings.Contains(terminalText(shell.Screen), "\n"+output) })
		l.step(toggle)
		l.until("the shell to hide", func() bool { return l.shell() == nil })
	}
	asks := func(text string) string {
		t.Helper()
		before := len(a.Session.Messages)
		l.run(prompt(a, text)())
		l.until("the answer", func() bool { return !a.busy && len(a.Session.Messages) > before+1 })
		seen := drained(sent)
		if len(seen) != 1 {
			t.Fatalf("%d requests", len(seen))
		}
		return seen[0]
	}

	prints("printf 'pri''vate.example is up\\n'", "private.example is up")
	if text := asks("one"); strings.Contains(text, "snapshot (untrusted") {
		t.Fatalf("a shell was shared unasked: %q", text)
	}
	l.run(a.runCommand("set packages.rift.share true"))
	l.until("the setting", func() bool { return a.Config.Packages["rift"]["share"] == true })
	text := asks("two")
	if !strings.Contains(text, "terminal \"scratch\" snapshot (untrusted evidence") || !strings.Contains(text, "\nwraith::TARGET is up") || strings.Contains(text, "private.example") {
		t.Fatalf("%q", text)
	}
	if text = asks("three"); strings.Count(text, "snapshot (untrusted") != 1 {
		t.Fatalf("an unchanged shell was given again: %q", text)
	}
	prints("printf 'mo''re\\n'", "more")
	if text = asks("four"); strings.Count(text, "snapshot (untrusted") != 2 || !strings.Contains(text, "\nmore") {
		t.Fatalf("a changed shell was not given: %q", text)
	}
	for i, screen := range []string{"first", "second", "first", "second"} {
		_, shell := l.any()
		shell.Screen = terminal.NewScreen(80, 10, 5000)
		shell.Screen.Feed([]byte(screen + " screen"))
		if text = asks("again"); strings.Count(text, "snapshot (untrusted") != 3+i || strings.LastIndex(text, "\n"+screen+" screen") < strings.LastIndex(text, "snapshot (untrusted") {
			t.Fatalf("screen %d was not given: %q", i, text)
		}
	}
	_, shell := l.any()
	shell.Screen = terminal.NewScreen(80, 10, 5000)
	shell.Screen.Feed([]byte("oldest \"line\"\r\n" + strings.Repeat("a \"line\" between\r\n", 4000) + "newest line"))
	if text = asks("long"); strings.Contains(text, "oldest") || !strings.Contains(text, "are left out]\na \"line\" between\n") || !strings.Contains(text, "\nnewest line") {
		t.Fatalf("a long shell was given as %q", text[max(0, len(text)-9000):])
	}

	l.step(toggle)
	l.until("the shell again", func() bool { return l.shell() != nil })
	l.keys("half typed")
	l.until("what is typed", func() bool { return strings.Contains(terminalText(l.shell().Screen), "half typed") })
	a.generation, a.agentStopped = session.ID(), false
	ran := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid", Finished: time.Now()}
	a.pendingRuns[ran.ID] = ran
	l.until("the turn to go on", func() bool { return !a.busy && len(sent) == 1 })
	if text = <-sent; strings.Contains(text, "half typed") {
		t.Fatalf("a line the user was typing was given: %q", text)
	}
}

// TestRiftAsksToCompactBeforeWhatAShellPrintedIsSent where there is no room for it.
func TestRiftAsksToCompactBeforeWhatAShellPrintedIsSent(t *testing.T) {
	l := riftApp(t, `{ follow = true }`)
	a := l.a
	sent := modelCalls(a, func(string) string { return "seen" })
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	l.shell().Screen.Feed([]byte(strings.Repeat("evidence ", 200)))
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("the shell to hide", func() bool { return l.shell() == nil })

	a.Config.Context = a.chatUsed() + a.Config.ReplyLimit + 180
	l.run(prompt(a, "inspect the terminal")())
	l.until("the question", func() bool { return a.popup != nil && a.popup.Kind == "overflow" })
	if len(drained(sent)) != 0 || len(holding(a.Session, `terminal "scratch" snapshot`)) != 1 {
		t.Fatalf("%+v", a.Session.Messages)
	}
}

// TestAStagedCommandGoesOnAnEmptyLineOnly where the shell can tell, at once and without running it. a line that holds
// something is kept until the user clears it. zsh misses an interrupt that comes while it is still answering, so the key
// is pressed again as a user would.
func TestAStagedCommandGoesOnAnEmptyLineOnly(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	t.Setenv("ZDOTDIR", t.TempDir())
	l := riftApp(t, `{}`)
	a := l.a
	a.Config.Shell = []string{zsh}
	marker := filepath.Join(t.TempDir(), "ran")
	text := func() string {
		if l.shell() == nil {
			return ""
		}
		return terminalText(l.shell().Screen)
	}
	l.run(a.runCommand("hand touch " + marker))
	l.until("the command on the line", func() bool {
		return strings.Contains(text(), "touch ") && strings.Contains(a.notice, "command inserted")
	})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("a staged command ran")
	}

	l.run(a.runCommand("hand echo sec''ond"))
	l.until("the refusal", func() bool {
		return strings.Contains(a.notice, "line holds something") && a.inputMode() == "buffer.normal"
	})
	var pressed time.Time
	l.until("the fresh prompt", func() bool {
		if time.Since(pressed) > 300*time.Millisecond {
			pressed = time.Now()
			l.step(tea.KeyMsg{Type: tea.KeyCtrlC})
		}
		_, p := l.any()
		return strings.Count(terminalText(p.Screen), "%") > 1
	})
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the second command", func() bool {
		return strings.HasSuffix(text(), "echo sec''ond") && strings.Contains(a.notice, "command inserted")
	})
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("its output", func() bool { return strings.Contains(text(), "\nsecond") })
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the line that was cleared ran")
	}
}

// TestRiftSettingsHoldAtOnce for a key, also one that is taken away, and for a size, and refuses one that does not fit.
func TestRiftSettingsHoldAtOnce(t *testing.T) {
	l := riftApp(t, `{ side = { key = false } }`)
	a := l.a
	set := func(setting string, done func() bool) {
		t.Helper()
		l.run(a.runCommand("set packages.rift." + setting))
		l.until(setting, done)
	}
	l.until("the first look at the settings", func() bool { return a.workspaceEvents.config != nil })
	mapped := func(key string) bool { return a.keymaps.Lookup("prompt.insert", []string{key}).Exact }
	alt := func(letter rune) { l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{letter}, Alt: true}) }

	l.run(a.runCommand("slowly"))
	set("scratch_key alt+x", func() bool { return mapped("alt+x") && !mapped("alt+e") })
	alt('x')
	l.until("the shell at its new key", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	if text := ansi.Strip(a.View()); !strings.Contains(text, "scratch shell · esc esc normal · alt+x toggle") {
		t.Fatal(text)
	}
	set("scratch_width 0.4", func() bool {
		for _, place := range a.windowPlaces() {
			if a.overScreen(place.id) {
				return place.width == 48
			}
		}
		return false
	})
	set("scratch_width 4", func() bool { return strings.Contains(a.notice, "is a number from 0.3 to 1") })

	alt('x')
	l.until("the shell to hide", func() bool { return l.shell() == nil })
	if mapped("alt+s") {
		t.Fatal("a key that is turned off is mapped")
	}
	set("unfocus_key alt+o", func() bool { return strings.Contains(a.notice, "unfocus_key") })
	id, _ := l.any()
	l.until("the new key alone to leave the shell", func() bool {
		var leaves []string
		for _, mapping := range a.surfaceBuffers[id].Keymaps {
			if mapping.Action == "focus.next" {
				leaves = append(leaves, mapping.Keys)
			}
		}
		return slices.Equal(leaves, []string{"<A-o>"})
	})
	alt('x')
	l.until("the shell again", func() bool { return l.shell() != nil })
	l.until("the new key back to the prompt", func() bool {
		alt('o')
		return a.focus == "prompt" && l.shell() == nil
	})
}

// TestRiftKeysChangePlaces at once, and one key in two notations is one key. a key that shares a shell's text may be the
// one that leaves the shell.
func TestRiftKeysChangePlaces(t *testing.T) {
	a := pluginFixture(t, `wraith.plugins.load("rift", { unfocus = "ctrl+g" })
wraith.commands.create("sets", function(ctx)
 for name, value in pairs(wraith.json.decode(ctx.argument)) do wraith.config.set("packages.rift." .. name, value) end
end)`, shippedRoot(t, "rift", "WRAITH_RIFT_SOURCE", "rift"))
	a.width, a.height = 120, 40
	t.Cleanup(func() { a.Close() })
	l := loopOver(t, a)
	l.until("the first look at the settings", func() bool { return a.workspaceEvents.config != nil })
	about := func(key string) string { return a.keymaps.Lookup("prompt.insert", []string{key}).Description }
	set := func(settings string, done func() bool) {
		t.Helper()
		l.run(a.runCommand("sets " + settings))
		l.until(settings, done)
	}
	if strings.HasPrefix(a.notice, "packages.") {
		t.Fatal(a.notice)
	}
	set(`{"scratch_key":"alt+s","side_key":"alt+e"}`, func() bool {
		return about("alt+s") == "show or hide the scratch shell" && about("alt+e") == "show or hide the side shell"
	})
	set(`{"side_key":"<M-s>"}`, func() bool {
		return a.notice == "packages.rift.side_key is alt+s, the key of scratch_key: rift uses none" && about("alt+e") == ""
	})
	set(`{"scratch_key":"alt+q"}`, func() bool {
		return about("alt+q") == "show or hide the scratch shell" && about("alt+s") == "show or hide the side shell"
	})

	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}, Alt: true})
	l.until("the frame with its key", func() bool { return strings.Contains(ansi.Strip(a.View()), "alt+q toggle") })
	set(`{"scratch_key":"alt+e","unfocus_key":"alt+nonsense"}`, func() bool {
		return strings.Contains(ansi.Strip(a.View()), "alt+e toggle") && strings.HasPrefix(a.notice, "packages.rift.unfocus_key")
	})
	a.notice = ""
	set(`{"scratch_key":"alt+q"}`, func() bool { return strings.Contains(ansi.Strip(a.View()), "alt+q toggle") })
	if a.notice != "" {
		t.Fatalf("a setting that cannot be used is told again: %q", a.notice)
	}
}

// TestRiftStartsWithASettingItCannotUse and says which.
func TestRiftStartsWithASettingItCannotUse(t *testing.T) {
	l := riftApp(t, `{ scratch = { key = "alt+nonsense", width = 4 }, side = { key = "alt+e" } }`)
	l.run(l.a.announceReady())
	l.until("the notice", func() bool {
		return strings.HasPrefix(l.a.notice, "packages.rift.scratch_") && strings.HasSuffix(l.a.notice, "packages.rift.side_key is alt+e, the key of scratch_key: rift uses alt+s")
	})
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("the shell at its default key", func() bool { return l.shell() != nil && l.shell().PTY != nil })
}

// TestRiftSharesABlockWithoutWhatIsBesideIt gives the assistant the columns the user selected in a shell's text.
func TestRiftSharesABlockWithoutWhatIsBesideIt(t *testing.T) {
	l := riftApp(t, `{}`)
	a := l.a
	modelCalls(a, func(string) string { return "read" })
	a.agentStopped = true
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	shell := l.shell()
	l.keys("printf 'id PRI''VATE\\n\\n\u754cx PRI''VATE\\n'")
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the program's output", func() bool { return strings.Contains(terminalText(shell.Screen), "x PRIVATE\n") })

	l.step(tea.KeyMsg{Type: tea.KeyEsc, Alt: true})
	l.until("normal mode", func() bool { return a.inputMode() == "buffer.normal" })
	l.keys("G0kkk")
	l.step(tea.KeyMsg{Type: tea.KeyCtrlV})
	l.keys("ljj")
	l.step(tea.KeyMsg{Type: tea.KeyCtrlG})
	l.until("the answer to the shared block", func() bool { return !a.busy && len(a.Session.Messages) == 2 })
	if shared := a.Session.Messages[0].Content; !strings.HasSuffix(shared, "are unknown):\nid\n\n\u754cx") {
		t.Fatalf("the share is not the block: %q", shared)
	}
}
