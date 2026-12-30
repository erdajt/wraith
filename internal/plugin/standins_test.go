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

// TestOnePackageProvidesThePrivateValues refuses a second one, keeps the first after a callback that fails, and is
// asked with what it registered last until it is unloaded.
func TestOnePackageProvidesThePrivateValues(t *testing.T) {
	r := openTestRuntime(t, `
package.preload.keys = function() return { setup = function()
 local function provide(text)
  wraith.standins.provide(function(ctx)
   wraith.invocation.finish(ctx.invocation.id, { values = { { name = "TOKEN", text = text .. ctx.data.session } } })
  end)
 end
 provide("first ")
 wraith.commands.create("again", function(ctx)
  provide(ctx.argument)
  if ctx.argument == "fail" then error("no") end
 end, "again", { arguments = true })
 wraith.commands.create("refresh", function() wraith.standins.refresh() end)
end } end
wraith.plugins.load("keys")
local good, why = pcall(wraith.standins.provide, function() end)
assert(not good and tostring(why):find("another package"), tostring(why))
wraith.standins.refresh()
wraith.commands.create("other", function() wraith.commands.create("more", function() end) end)
wraith.commands.create("drop", function() wraith.plugins.unload("keys") end)`)
	run := func(name, argument string) Result {
		t.Helper()
		entry, found := r.Manifest().LookupCommand(name)
		if !found {
			t.Fatalf("no command %s", name)
		}
		pending, err := r.Submit(entry.Binding.Callback, "", map[string]any{"argument": argument}, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Manifest != nil {
			if err := r.Acknowledge(result.Revision, true); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	first := *r.Manifest().Standins
	asks := func(p StandinProvider) error {
		invocation, err := r.BeginInvocation(t.Context(), InvocationRequest{Binding: p.Binding(), Data: []byte(`{"session":"one"}`)})
		if err == nil {
			invocation.Close()
		}
		return err
	}

	if err := asks(first); err != nil {
		t.Fatal(err)
	}
	if result := run("refresh", ""); len(result.Effects) != 1 || result.Effects[0].Name != "standins.refresh" {
		t.Fatalf("%+v", result.Effects)
	}
	if result := run("other", ""); result.Err != nil || asks(first) != nil {
		t.Fatalf("another registration took the callback away: %v", result.Err)
	}
	if result := run("again", "fail"); result.Err == nil || *r.Manifest().Standins != first {
		t.Fatalf("a callback that failed changed who provides: %v", result.Err)
	}
	if result := run("again", "second "); result.Err != nil || asks(first) == nil || asks(*r.Manifest().Standins) != nil {
		t.Fatalf("the old callback is still asked: %v", result.Err)
	}
	last := *r.Manifest().Standins
	if result := run("drop", ""); result.Err != nil || r.Manifest().Standins != nil || asks(last) == nil {
		t.Fatalf("an unloaded package still provides: %v", result.Err)
	}
}
