package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/config"
)

func openTestRuntime(t *testing.T, source string) *Runtime {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := openAt(t.Context(), dir, config.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.Close()
		select {
		case <-r.Done():
		case <-time.After(3 * time.Second):
			t.Error("runtime did not finish closing")
		}
	})
	return r
}

func receiveResult(t *testing.T, result <-chan Result) Result {
	t.Helper()
	select {
	case got := <-result:
		return got
	case <-time.After(3 * time.Second):
		t.Fatal("callback result did not arrive")
		return Result{}
	}
}

func TestPublicationRequiresHostDecisionBeforeDependentCallback(t *testing.T) {
	r := openTestRuntime(t, `wraith.commands.create("load", function()
 wraith.commands.create("child", function() wraith.notify("child") end)
end)`)
	m := r.Manifest()
	pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	change := receiveResult(t, pending)
	if change.Err != nil || change.Manifest == nil || len(change.Manifest.Commands) != 2 {
		t.Fatalf("publication: %+v", change)
	}
	if len(r.Manifest().Commands) != 1 {
		t.Fatal("unacknowledged registry became visible")
	}
	if err := r.Acknowledge(change.Revision, true); err != nil {
		t.Fatal(err)
	}
	if err := r.Acknowledge(change.Revision, true); err == nil {
		t.Fatal("duplicate acknowledgement accepted")
	}
	m = r.Manifest()
	child, err := r.Submit(m.Commands[1].Callback, "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	got := receiveResult(t, child)
	if got.Err != nil || len(got.Effects) != 1 || got.Effects[0].Argument != "child" {
		t.Fatalf("dependent callback: %+v", got)
	}
}

// TestAKeyKeepsItsCallbackUntilTheHostTakesItIn when another callback registers something in between.
func TestAKeyKeepsItsCallbackUntilTheHostTakesItIn(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("open", function()
	local buffer = wraith.buffers.create({ lines = { "page" } })
	wraith.buffers.set_keymap(buffer, "buffer.normal", "x", function() wraith.notify("pressed") end)
end)
wraith.commands.create("other", function()
	wraith.commands.create("late", function() end, "late", { replace = true })
end)`)
	run := func(id string) Result {
		m := r.Manifest()
		pending, err := r.Submit(id, "", nil, m.Config)
		if err != nil {
			t.Fatal(err)
		}
		got := receiveResult(t, pending)
		if got.Err != nil {
			t.Fatal(got.Err)
		}
		if got.Manifest != nil {
			if err := r.Acknowledge(got.Revision, true); err != nil {
				t.Fatal(err)
			}
		}
		return got
	}

	commands := r.Manifest().Commands
	opened := run(commands[0].Callback)
	run(commands[1].Callback)
	key := opened.Effects[len(opened.Effects)-1].Data.(SurfaceMutation).Binding.Action
	if !slices.Contains(r.Manifest().Callbacks, key) {
		t.Fatal("the callback of a key on its way was dropped")
	}

	for _, effect := range opened.Effects {
		if _, err := r.Surfaces().Apply(effect.Data.(SurfaceMutation)); err != nil {
			t.Fatal(err)
		}
	}
	if pressed := run(key); len(pressed.Effects) != 1 || pressed.Effects[0].Argument != "pressed" || len(r.Surfaces().mapped) != 0 {
		t.Fatalf("the key does not run its callback: %+v", pressed)
	}

	run(commands[0].Callback)
	if r.Surfaces().RevokeOwner("config"); len(r.Surfaces().mapped) != 0 {
		t.Fatal("the callback of a key is kept for an owner that is gone")
	}
}

func TestRejectedAndFailedRegistrationRestorePreviousCallbacks(t *testing.T) {
	for _, mode := range []string{"reject", "error"} {
		t.Run(mode, func(t *testing.T) {
			r := openTestRuntime(t, `wraith.commands.create("change", function(ctx)
 wraith.commands.create("old", function() wraith.notify("new") end, "new", {replace=true})
 if ctx.mode == "error" then error("rollback") end
end)
wraith.commands.create("old", function() wraith.notify("old") end)`)
			m := r.Manifest()
			pending, err := r.Submit(m.Commands[0].Callback, "", map[string]any{"mode": mode}, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			got := receiveResult(t, pending)
			if mode == "reject" {
				if got.Manifest == nil || r.Acknowledge(got.Revision, false) != nil {
					t.Fatalf("rejected publication: %+v", got)
				}
			} else if got.Err == nil || got.Manifest != nil {
				t.Fatalf("failed registration survived: %+v", got)
			}
			old, err := r.Submit(m.Commands[1].Callback, "", nil, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			got = receiveResult(t, old)
			if got.Err != nil || len(got.Effects) != 1 || got.Effects[0].Argument != "old" {
				t.Fatalf("original callback lost: %+v", got)
			}
		})
	}
}

func TestCloseCancelsWaitingRegistryPublication(t *testing.T) {
	r := openTestRuntime(t, `wraith.commands.create("load", function()
 wraith.commands.create("child", function() end)
end)`)
	m := r.Manifest()
	pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	change := receiveResult(t, pending)
	if change.Manifest == nil {
		t.Fatalf("missing publication: %+v", change)
	}
	r.Close()
	if err := r.Acknowledge(change.Revision, true); err == nil {
		t.Fatal("closed runtime accepted publication")
	}
	select {
	case <-r.Done():
	case <-time.After(time.Second):
		t.Fatal("publication blocked shutdown")
	}
}
