package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

func TestLuaProviderSettingsPersistWithoutCopyingCredentials(t *testing.T) {
	for _, change := range []string{"model", "context", "provider"} {
		t.Run(change, func(t *testing.T) {
			a := pluginFixture(t, `
wraith.config.setup({providers={proof={kind="plugin",model="first",api_key="private-key",headers={authorization="private-header"}}}})
`)
			if change != "provider" {
				a.Config.Provider = "proof"
				a.Config.Model = "first"
				a.Session.Model = "first"
			}
			switch change {
			case "model":
				a.activateProvider("proof", "second", "auto")
			case "context":
				a.setContext("32768")
			case "provider":
				a.activateProvider("proof", "first", "auto")
			}
			saved, err := config.LoadDirectory(a.Paths.Config)
			if err != nil {
				t.Fatal(err)
			}
			profile := saved.Providers["proof"]
			if profile.Kind != "plugin" {
				t.Fatalf("profile was not saved: %+v; %s", profile, a.notice)
			}
			if change == "model" && (profile.Model != "second" || a.Session.Model != "second") {
				t.Fatalf("model selection was lost: %+v; %s", profile, a.notice)
			}
			if change == "context" && profile.ModelContexts["first"] != 32768 {
				t.Fatalf("model context was lost: %+v; %s", profile, a.notice)
			}
			data, err := os.ReadFile(config.File(a.Paths.Config))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "private-key") || strings.Contains(string(data), "private-header") {
				t.Fatal("lua credentials leaked into yaml")
			}
		})
	}
}

func TestSettingsPreserveYamlUnderLuaOverrides(t *testing.T) {
	a := pluginFixture(t, `
wraith.config.set("theme", "nord")
wraith.config.set("providers.openai.api_key", "lua-only-key")
wraith.keymap.set("chat.normal", "x", function() end)
`)
	base := config.Default()
	base.Theme = "rose-pine"
	if err := config.Save(config.File(a.Paths.Config), base); err != nil {
		t.Fatal(err)
	}
	a.set("appearance.background", "inherit")
	saved, err := config.LoadDirectory(a.Paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Theme != "rose-pine" || saved.Appearance.Background != "inherit" || len(saved.Keymaps) != 0 || saved.Providers["openai"].APIKey == "lua-only-key" {
		t.Fatal("saving an unrelated setting copied lua overrides into yaml")
	}
	if a.Config.Theme != "nord" || len(a.Config.Keymaps) != 1 {
		t.Fatal("saving a setting discarded the effective lua configuration")
	}
	a.settingsCategory("appearance")
	for _, item := range a.popup.Items {
		if item.Value == "theme" && item.Detail == `"nord"` {
			t.Fatal("settings did not mark the lua override")
		}
	}
}

// TestTheEditorSavesTheConfigurationAsItWasWritten with its comments and its order, or leaves the file alone.
func TestTheEditorSavesTheConfigurationAsItWasWritten(t *testing.T) {
	const mine = "# my settings\ntips: true # keys\npackages:\n  wide: {width: 0.7}\nversion: 5\ntheme: nord\n"
	const changed = "changed while the editor was open"
	const older = "# old\nversion: 4\nexecution:\n  mode: auto\n"
	for name, test := range map[string]struct{ before, after, meanwhile, refused, kept string }{
		"comments":           {before: mine, after: strings.Replace(mine, "0.7}", "0.3} # narrow", 1)},
		"earlier version":    {before: older, after: older + "tips: true\npackages: {wide: {width: 0.3}}\n"},
		"raised version":     {before: older, after: "version: 5\npackages: {wide: {width: 0.3}}\n", kept: older},
		"changed meanwhile":  {before: mine, after: mine + "threads: 2\n", meanwhile: mine + "# more\n", refused: changed},
		"removed meanwhile":  {before: mine, after: mine + "threads: 2\n", meanwhile: "gone", refused: changed},
		"from only comments": {before: "# nothing yet\n", after: "# nothing yet\npackages: {wide: {width: 0.3}}\n"},
		"unknown setting":    {before: mine, after: mine + "thread: 2\n", refused: "field thread not found"},
		"no number":          {before: mine, after: mine + "context: -1\n", refused: "context must be"},
		"value of a package": {before: mine, after: strings.Replace(mine, "0.7", "wide", 1), refused: "packages.wide.width"},
	} {
		t.Run(name, func(t *testing.T) {
			a := widened(t, "")
			file := config.File(a.Paths.Config)
			if err := os.WriteFile(file, []byte(test.before), 0o600); err != nil {
				t.Fatal(err)
			}
			if a.settingMenu("edit") == nil {
				t.Fatal(a.notice)
			}
			edit := a.editorFile
			if opened, err := os.ReadFile(edit.Path); err != nil || string(opened) != test.before {
				t.Fatalf("the editor got %q, %v", opened, err)
			}
			if err := os.WriteFile(edit.Path, []byte(test.after), 0o600); err != nil {
				t.Fatal(err)
			}

			want := test.after
			if test.refused != "" {
				want = test.before
			}
			if test.meanwhile == "gone" {
				want = ""
				os.Remove(file)
			} else if test.meanwhile != "" {
				want = test.meanwhile
				if err := os.WriteFile(file, []byte(want), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			saves(t, a, editedMsg{Kind: "config", File: edit})

			if got, _ := os.ReadFile(file); string(got) != want {
				t.Fatalf("config.yaml is %q: %s", got, a.notice)
			}
			if kept, _ := os.ReadFile(file + ".v4"); string(kept) != test.kept {
				t.Fatalf("kept %q", kept)
			}
			_, err := os.Stat(edit.Path)
			if retained := err == nil; retained != (test.refused != "") || !strings.Contains(a.notice, test.refused) {
				t.Fatalf("the edit is there: %t, %s", retained, a.notice)
			}
			if width := a.Config.Packages["wide"]["width"]; (width == 0.3) != (test.refused == "") {
				t.Fatalf("the width is %v", width)
			}
		})
	}
}

// TestTheEditorWritesAMissingConfiguration before it opens it.
func TestTheEditorWritesAMissingConfiguration(t *testing.T) {
	a := fixture(t)
	if a.settingMenu("edit") == nil {
		t.Fatal(a.notice)
	}
	written, err := os.ReadFile(config.File(a.Paths.Config))
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := os.ReadFile(a.editorFile.Path); err != nil || string(opened) != string(written) || len(opened) == 0 {
		t.Fatalf("the editor got %q, %v", opened, err)
	}
}

// TestALinkedFileOfTheConfigurationStaysLinked whichever way it is saved.
func TestALinkedFileOfTheConfigurationStaysLinked(t *testing.T) {
	for name, save := range map[string]func(a *App) string{
		"config.yaml": func(a *App) string {
			a.settingMenu("edit")
			if err := os.WriteFile(a.editorFile.Path, []byte("# edited\ntips: true\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			saves(t, a, editedMsg{Kind: "config", File: a.editorFile})
			return "# edited"
		},
		"config.yaml by /set": func(a *App) string { a.set("threads", "3"); return "threads: 3" },
		"instructions.md": func(a *App) string {
			a.runCommand("instructions")
			if err := os.WriteFile(a.editorFile.Path, []byte("be brief\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			saves(t, a, editedMsg{Kind: "instructions", File: a.editorFile})
			return "be brief"
		},
		"instructions.md by /remember": func(a *App) string { a.runCommand("remember use tabs"); return "use tabs" },
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			file, _, _ := strings.Cut(name, " ")
			target, link := filepath.Join(t.TempDir(), "mine"), filepath.Join(a.Paths.Config, file)
			if err := os.WriteFile(target, []byte("# mine\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if file == "config.yaml" {
				if err := os.WriteFile(target, []byte("tips: true\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			want := save(a)
			if to, _ := os.Readlink(link); to != target {
				t.Fatalf("the link leads to %q: %s", to, a.notice)
			}
			if text, err := os.ReadFile(target); err != nil || !strings.Contains(string(text), want) {
				t.Fatalf("the file holds %q, %v: %s", text, err, a.notice)
			}
		})
	}
}

// TestInstructionsChangedOnDiskAreNotLost by the editor or by /remember.
func TestInstructionsChangedOnDiskAreNotLost(t *testing.T) {
	a := fixture(t)
	file := filepath.Join(a.Paths.Config, "instructions.md")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	holds := func(want string) {
		t.Helper()
		if text, err := os.ReadFile(file); err != nil || string(text) != want {
			t.Fatalf("the file holds %q, %v: %s", text, err, a.notice)
		}
	}
	a.runCommand("instructions")
	write(a.editorFile.Path, "first\n")
	saves(t, a, editedMsg{Kind: "instructions", File: a.editorFile})
	holds("first\n")

	write(file, "written elsewhere\n")
	a.runCommand("remember use tabs")
	holds("written elsewhere\n- use tabs\n")
	if a.Instructions != "written elsewhere\n- use tabs\n" {
		t.Fatalf("wraith holds %q", a.Instructions)
	}

	a.editing = false
	write(file, "again elsewhere\n")
	a.runCommand("instructions")
	edit := a.editorFile
	if text, err := os.ReadFile(edit.Path); err != nil || string(text) != "again elsewhere\n" {
		t.Fatalf("the editor got %q, %v", text, err)
	}
	write(edit.Path, "mine\n")
	write(file, "and once more\n")
	saves(t, a, editedMsg{Kind: "instructions", File: edit})
	holds("and once more\n")
	if _, err := os.Stat(edit.Path); err != nil || !strings.Contains(a.notice, "changed while the editor was open") || !strings.Contains(a.notice, edit.Path) {
		t.Fatalf("the edit is lost: %v, %s", err, a.notice)
	}
}
