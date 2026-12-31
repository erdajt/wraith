package ui

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/config/configtest"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/session"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func fixture(t testing.TB) *App {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(root+"/config", 0700); err != nil {
		t.Fatal(err)
	}
	c := configtest.Themed()
	c.Tips = true
	c.ReplyLimit = 2048
	c.Shell = []string{"/bin/sh", "-i"}
	a, err := New(c, config.Paths{Config: root + "/config", Data: root + "/data", Cache: root + "/cache"}, session.New("test-model"), false)
	if err != nil {
		t.Fatal(err)
	}

	a.Session.Named = true
	t.Cleanup(a.Close)
	return a
}
func key(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func TestModelCommandDiscoversAndSwitchesInstalledModels(t *testing.T) {
	a := fixture(t)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/show" {
			return response(`{"capabilities":["completion","thinking"],"model_info":{"family.context_length":32768}}`), nil
		}
		if r.Method != "GET" || r.URL.Path != "/api/tags" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}

		return response(`{"models":[{"name":"zeta","size":9000000000},{"name":"alpha","size":1000000000}]}`), nil
	})
	cmd := a.runCommand("model")
	if cmd == nil {
		t.Fatal("missing model request")
	}

	a.Update(cmd())

	if a.popup.Kind != "models" || a.popup.Items[0].Value != "alpha" {
		t.Fatal("installed models not sorted")
	}

	a.Config.Thinking = "high"
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || saved.Model != "alpha" || a.Config.Thinking != "auto" {
		t.Fatalf("switch not persisted: %+v, %v", saved, err)
	}
}

// TestTheModelPickerTakesAThinkingLevelSideways chooses the level on the model's own row, with vim keys and arrows.
func TestTheModelPickerTakesAThinkingLevelSideways(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 100, 30
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/show" {
			return response(`{"capabilities":["completion","thinking"],"model_info":{"family.context_length":32768}}`), nil
		}
		return response(`{"models":[{"name":"zeta"},{"name":"alpha"}]}`), nil
	})
	a.Update(a.runCommand("think")())
	if a.popup == nil || a.popup.Kind != "models" || !strings.Contains(a.popup.Items[0].Detail, "32k context") {
		t.Fatalf("think does not open the models with what each one takes: %+v", a.popup)
	}

	for _, step := range []struct {
		key  tea.KeyMsg
		want string
	}{{key("h"), "auto"}, {key("l"), "on"}, {tea.KeyMsg{Type: tea.KeyRight}, "off"}, {key("l"), "off"}, {tea.KeyMsg{Type: tea.KeyLeft}, "on"}} {
		a.menuKey(step.key)
		if got := a.popup.level("alpha"); got != step.want {
			t.Fatalf("after %s the level is %s, not %s", step.key, got, step.want)
		}
	}
	if view := a.View(); !strings.Contains(view, "‹ on ›") {
		t.Fatalf("the level chosen is not on the row:\n%s", view)
	}

	a.menuKey(key("j"))
	a.menuKey(key("k"))
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	if a.Config.Model != "alpha" || a.Config.Thinking != "on" || a.Config.Providers["ollama"].Model != "alpha" {
		t.Fatalf("the model and its level are not taken together: %s %s", a.Config.Model, a.Config.Thinking)
	}
}

func TestDiscardOverflowDoesNotSendStaleDraft(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("retain this draft")
	a.pendingPrompt = a.Prompt.String()
	a.roomQuestion("compact?", item{"yes", "yes", ""}, item{"no", "no", ""}).open()
	a.menuKey(tea.KeyMsg{Type: tea.KeyEsc})

	if a.pendingPrompt != "" || a.Prompt.String() != "retain this draft" {
		t.Fatal("closing overflow changed the draft or left a pending send")
	}
}

func TestInvalidSavedConfigRetainsEditedFile(t *testing.T) {
	a := fixture(t)
	f, err := editor.Prepare(a.Paths.Cache, ".json", "{}")
	if err != nil {
		t.Fatal(err)
	}

	if err = os.WriteFile(f.Path, []byte(`{"context":-1}`), 0600); err != nil {
		t.Fatal(err)
	}

	saves(t, a, editedMsg{Kind: "config", File: f})

	if _, err = os.Stat(f.Path); err != nil {
		t.Fatal("invalid edits were deleted")
	}

	if a.Config.Context != 0 || !strings.Contains(a.notice, f.Path) {
		t.Fatal("invalid config replaced settings or recovery path missing")
	}
}

func TestDemoCommandsCannotWriteUserData(t *testing.T) {
	a := fixture(t)
	a.demo = true

	for _, cmd := range []string{"remember change", "clear", "export " + filepath.Join(a.Paths.Data, "export.md"), "restore x", "model"} {
		a.runCommand(cmd)
	}

	if _, err := os.Stat(a.Paths.Data); !os.IsNotExist(err) {
		t.Fatal("demo created data")
	}

	if a.Instructions != "" {
		t.Fatal("demo changed persistent instructions")
	}
}

func TestSpaceEventsSurvivePromptAndCommandEditing(t *testing.T) {
	a := fixture(t)

	for _, k := range []tea.KeyMsg{key("host"), {Type: tea.KeySpace, Runes: []rune{' '}}, key("name")} {
		a.key(k)
	}

	if a.Prompt.String() != "host name" {
		t.Fatalf("prompt lost space: %q", a.Prompt.String())
	}

	a.commandMode = true

	for _, k := range []tea.KeyMsg{key("set"), {Type: tea.KeySpace, Runes: []rune{' '}}, key("context")} {
		a.key(k)
	}

	if a.command != "set context" {
		t.Fatalf("command lost space: %q", a.command)
	}
}

// syncJobs routes job updates and takes the current conversation's next step.
func (a *App) syncJobs() tea.Cmd {
	a.drainJobs()
	return a.advance()
}
