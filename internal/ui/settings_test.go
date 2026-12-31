package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/session"
)

func TestSettingsPersist(t *testing.T) {
	a := fixture(t)
	a.settingMenu("terminal.background")

	if len(a.popup.Items) == 0 {
		t.Fatal("missing choices")
	}

	a.set("terminal.background", "theme")
	a.set("terminal.scrollback", "900")
	c, err := config.Load(a.Paths.Config + "/config.yaml")
	if err != nil || c.Terminal.Background != "theme" || c.Terminal.Scrollback != 900 {
		t.Fatalf("not persisted: %+v %v", c, err)
	}

	a.set("terminal.scrollback", "200000")

	if a.Config.Terminal.Scrollback != 900 {
		t.Fatal("invalid depth accepted")
	}

	a.set("reply_limit", "3000")
	if a.settingMenu("reply_limit"); a.popup.Items[a.popup.Index].Label != "3000" || a.popup.Items[1].Label != "0" {
		t.Fatalf("the choice does not stand on the value that holds: %+v", a.popup)
	}
}

func TestClearKeepsPreviousSessionAvailable(t *testing.T) {
	a := fixture(t)
	previous := a.Session.ID
	a.Session.Messages = []session.Message{{Role: "user", Content: "retain this"}}
	a.Instructions = "persistent preference"
	a.runCommand("clear")

	if a.Session.ID == previous || len(a.Session.Messages) != 0 || a.Instructions != "persistent preference" {
		t.Fatal("clear did not create a clean chat")
	}

	saved, err := a.Store.Load(previous)
	if err != nil || saved.Messages[0].Content != "retain this" {
		t.Fatalf("previous chat lost: %v", err)
	}
}

func TestFilteredSettingsSelectWithOneEnter(t *testing.T) {
	a := fixture(t)
	a.settingsMenu()
	a.key(key("/"))
	a.key(key("appearance"))
	a.key(tea.KeyMsg{Type: tea.KeyEnter})

	if a.popup == nil || a.popup.Title != "settings · appearance" {
		t.Fatal("first enter did not choose filtered category")
	}

	a.key(key("/"))
	a.key(key("background"))
	a.key(tea.KeyMsg{Type: tea.KeyEnter})

	if a.popup == nil || a.popup.Kind != "value" || a.popup.Title != "appearance.background" {
		t.Fatal("first enter did not choose filtered setting")
	}
}

// TestANameThatIsNoSettingIsSaid instead of how a setting is written.
func TestANameThatIsNoSettingIsSaid(t *testing.T) {
	a := widened(t, "")
	for name, says := range map[string]string{
		"nothing": "unknown setting: nothing", "execution.nothing": "unknown setting: execution.nothing", "theme.dark": "unknown setting: theme.dark",
		"theme": "usage: /set context", "execution.tool_calls": "usage: /set context", "packages.wide.loud": "usage: /set context", "": "usage: /set context",
	} {
		if a.runCommand("set " + name); !strings.HasPrefix(a.notice, says) {
			t.Errorf("/set %s says %q", name, a.notice)
		}
	}
}

// TestAChoiceOpensOnWhatHolds so that enter changes nothing.
func TestAChoiceOpensOnWhatHolds(t *testing.T) {
	a := widened(t, "")
	a.Config.Theme = "phosphor"
	for setting, holds := range map[string]string{
		"theme": "phosphor", "execution.tool_calls": "150", "animations": "true", "packages.wide.loud": "false", "terminal.background": a.Config.Terminal.Background,
	} {
		a.settingMenu(setting)
		if got := a.popup.Items[a.popup.Index].Label; got != holds {
			t.Errorf("%s opens on %s, not on %s", setting, got, holds)
		}
	}
}

// TestSetTakesTheNumberOfAColor bare, as it takes a name.
func TestSetTakesTheNumberOfAColor(t *testing.T) {
	a := fixture(t)
	a.runCommand("set terminal.background 4")
	a.runCommand("set terminal.foreground 15")
	a.runCommand("set themes.nord.accent 6")
	if c := a.Config; c.Terminal.Background != "4" || c.Terminal.Foreground != "15" || c.Themes["nord"].Accent != "6" {
		t.Fatalf("%+v %s: %s", c.Terminal, c.Themes["nord"].Accent, a.notice)
	}
	if a.runCommand("set terminal.background 16"); !strings.Contains(a.notice, "terminal colors must be") {
		t.Fatal(a.notice)
	}
}
