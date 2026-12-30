package ui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
)

// riftLoop runs commands beside the test, as the real event loop does, so shell output arrives when it is ready.
type riftLoop struct {
	t     *testing.T
	a     *App
	inbox chan tea.Msg
	root  plugin.PackageRoot
}

// riftApp attaches the distributed terminal package to an isolated ui fixture with a plain shell.
func riftApp(t *testing.T, options string) *riftLoop {
	t.Helper()
	directory := os.Getenv("WRAITH_RIFT_SOURCE")
	if directory == "" {
		selected, err := distribution.Prepare(t.Context(), "rift", t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		directory = selected.Path
	}
	root := plugin.PackageRoot{Directory: directory, Namespaces: []string{"rift"}}
	a := pluginFixture(t, `require("rift").setup(`+options+`)`, root)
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
			l.step(msg)
		case <-time.After(10 * time.Millisecond):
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

// TestRiftOwnsTheShellsAndTheirNormalMode drives the scratch shell: typing, normal mode, hiding, restarts and staging.
func TestRiftOwnsTheShellsAndTheirNormalMode(t *testing.T) {
	l := riftApp(t, `{ restart = { delay = 50 } }`)
	a := l.a
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true}
	escape := tea.KeyMsg{Type: tea.KeyEsc}

	l.step(toggle)
	l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	shell := l.shell()
	if a.inputMode() != "terminal" || !strings.Contains(ansi.Strip(a.View()), "scratch shell · alt+e toggle · esc esc normal") {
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
	l.run(a.stageSnippet(pane{Path: "/tmp/snippet.sh", Language: "sh", Pending: "printf staged"}))
	l.until("the staged snippet in a shown shell", func() bool { return l.shell() != nil && l.shell().Pending == "printf staged" })
	if !strings.Contains(ansi.Strip(a.View()), "enter inserts") {
		t.Fatal("the staged command is not offered in the shell's window")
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

	next, err := plugin.OpenWithOptions(t.Context(), a.Paths.Config, a.Config, PluginActions(), plugin.Options{Paths: a.Paths, Packages: []plugin.PackageRoot{l.root}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.Close)
	a.pluginSerial++
	l.step(pluginReloadMsg{Serial: a.pluginSerial, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config), Runtime: next})
	if a.plugins != next || len(a.shells) != 0 || len(a.adrift) != 1 {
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
	a.loading = true
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true})
	l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	shell := l.shell()
	l.keys("printf 'ma''rk\\n'")
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the program's output", func() bool { return strings.Contains(terminalText(shell.Screen), "\nmark") })

	l.step(tea.KeyMsg{Type: tea.KeyEsc, Alt: true})
	l.until("normal mode from two escapes read at once", func() bool { return a.inputMode() == "buffer.normal" })
	l.keys("ggV")
	l.step(tea.KeyMsg{Type: tea.KeyCtrlG})
	l.until("the shared selection", func() bool { return len(a.Session.Messages) == 1 })
	if shared := a.Session.Messages[0].Content; !strings.Contains(shared, "ma''rk") || strings.Contains(shared, "\nmark") {
		t.Fatalf("the share is not the selected line: %q", shared)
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

// TestASnippetWaitsForTheShellThatIsShown stages a saved command in a shell kept across a reload, and keeps the word on
// it.
func TestASnippetWaitsForTheShellThatIsShown(t *testing.T) {
	l := riftApp(t, `{}`)
	a := l.a
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true}
	l.step(toggle)
	l.until("the scratch shell", func() bool { return l.shell() != nil && l.shell().PTY != nil })
	shell := l.shell()
	l.step(toggle)
	l.until("the shell to hide", func() bool { return l.shell() == nil })
	next, err := plugin.OpenWithOptions(t.Context(), a.Paths.Config, a.Config, PluginActions(), plugin.Options{Paths: a.Paths, Packages: []plugin.PackageRoot{l.root}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.Close)
	a.pluginSerial++
	l.step(pluginReloadMsg{Serial: a.pluginSerial, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config), Runtime: next})

	l.run(a.stageSnippet(pane{Path: "/tmp/notes.txt", Language: "txt"}))
	l.until("the kept shell shown for the snippet", func() bool { return l.shell() == shell })
	if a.snippet != nil || shell.Path != "/tmp/notes.txt" || !strings.Contains(a.notice, "no interpreter mapped for txt") {
		t.Fatalf("the snippet did not reach the shell with its reason: %q", a.notice)
	}
}

// TestAShellBesideTheConversationClosesThePageOverIt opens a side shell while an extension's page floats: the page
// goes.
func TestAShellBesideTheConversationClosesThePageOverIt(t *testing.T) {
	directory := os.Getenv("WRAITH_RIFT_SOURCE")
	if directory == "" {
		selected, err := distribution.Prepare(t.Context(), "rift", t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		directory = selected.Path
	}
	a := pluginFixture(t, `require("rift").setup({})
wraith.commands.create("page", function()
	local page = wraith.buffers.create({ lines = { "a page" } })
	wraith.windows.open(page, { kind = "float", position = "center", width_ratio = 0.5, height_ratio = 0.5, focus = true })
end)`, plugin.PackageRoot{Directory: directory, Namespaces: []string{"rift"}})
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
