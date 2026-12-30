package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestWhatAPackageHidesStaysHidden reloads without the package, and then goes on without any.
func TestWhatAPackageHidesStaysHidden(t *testing.T) {
	first := fixture(t)
	source := []byte(`wraith.standins.hide({ { name = "TOKEN", text = "a secret" } })`)
	if err := os.WriteFile(filepath.Join(first.Paths.Config, "init.lua"), source, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := LoadPlugin(t.Context(), first.Paths.Config, first.Config, first.Paths)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(first.Config, first.Paths, first.Session, false, r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.plugins.Close() })
	client := a.Client
	hides := func(when string) {
		t.Helper()
		if got := a.Variables.Redact("a secret"); got != "wraith::TOKEN" {
			t.Fatalf("%s: %q", when, got)
		}
		if got := client.Variables.Redact("a secret later"); !strings.HasPrefix(got, "wraith::TOKEN") {
			t.Fatalf("%s, a client taken before: %q", when, got)
		}
	}
	hides("at the start")

	replaced := func(source string, next func() tea.Cmd) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(a.Paths.Config, "init.lua"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		before := a.plugins
		if a.Update(next()()); a.plugins == before {
			t.Fatalf("the packages were not replaced: %s", a.notice)
		}
	}
	replaced(`wraith.standins.hide({ { name = "LATER", text = "later" } })`, a.reloadPlugins)
	hides("after a reload")
	if got := client.Variables.Redact("later"); got != "wraith::LATER" {
		t.Fatalf("a reload hides nothing: %q", got)
	}
	replaced(``, a.dropPackages)
	hides("without packages")
}
