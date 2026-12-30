package plugin

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/variables"
)

// TestAPackageHidesATextAtOnce hides while init.lua runs and in a callback whose effects are not applied yet.
func TestAPackageHidesATextAtOnce(t *testing.T) {
	r := openTestRuntime(t, `
wraith.standins.hide({ { name = "FIRST", text = "first secret" } })
wraith.commands.create("hide", function()
  wraith.standins.hide({ { name = "KEY", text = "line one\nline two" }, { name = "FIRST", text = "another" } })
end)`)
	view := variables.NewSnapshot(nil, nil).Within(r.Hidden())
	if got := view.Redact("a first secret, another"); got != "a wraith::FIRST, another" {
		t.Fatal(got)
	}

	result, err := r.Submit(r.Manifest().Commands[0].Callback, "", map[string]any{}, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	if got := receiveResult(t, result); got.Err != nil || len(got.Effects) != 0 || got.Manifest != nil {
		t.Fatalf("%+v", got)
	}
	if got := view.Redact(`"line one\nline two" another`); got != `"wraith::KEY" wraith::FIRST` {
		t.Fatal(got)
	}
}

// TestATextThatCannotBeHiddenRaises names the value and never shows its text.
func TestATextThatCannotBeHiddenRaises(t *testing.T) {
	for name, source := range map[string]string{
		"name":      `{ { name = "token", text = "a secret" } }`,
		"empty":     `{ { name = "TOKEN", text = "" } }`,
		"long":      `{ { name = "TOKEN", text = ("a secret"):rep(3000) } }`,
		"zero":      `{ { name = "TOKEN", text = "a secret\0" } }`,
		"reference": `{ { name = "TOKEN", text = "wraith::OTHER a secret" } }`,
		"field":     `{ { name = "TOKEN", value = "a secret" } }`,
		"many":      `(function() local all = {} for i = 1, 10001 do all[i] = { name = "TOKEN", text = "a secret " .. i } end return all end)()`,
	} {
		r := openTestRuntime(t, `
local good, why = pcall(wraith.standins.hide, `+source+`)
print(tostring(good) .. " " .. tostring(why))
wraith.standins.hide({ { name = "AFTER", text = "after" } })`)
		said := r.Manifest().Diagnostics[0]
		if !strings.HasPrefix(said, "false ") || strings.Contains(said, "a secret") {
			t.Errorf("%s: %s", name, said)
		}
		if got := variables.NewSnapshot(nil, nil).Within(r.Hidden()).Redact("a secret after"); got != "a secret wraith::AFTER" {
			t.Errorf("%s: %s", name, got)
		}
	}
}
