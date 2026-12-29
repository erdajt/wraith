package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// driveManagerStartup publishes registrations before delivering real resource and replay effects.
func driveManagerStartup(t *testing.T, r *Runtime, first Result, stop string, reject ...func(Result) bool) []string {
	t.Helper()
	var effects []Effect
	var notices []string
	stopped := false
	accept := func(result Result) {
		t.Helper()
		if result.Err != nil {
			t.Fatal(result.Err)
		}
		if diagnostics := r.Diagnostics(); len(diagnostics) != 0 {
			t.Fatalf("startup observer failed: %v", diagnostics)
		}
		if result.Manifest != nil {
			if len(reject) > 0 && reject[0](result) {
				if err := r.Acknowledge(result.Revision, false); err != nil {
					t.Fatal(err)
				}
				effects, stopped = nil, true
				return
			}
			if err := r.Acknowledge(result.Revision, true); err != nil {
				t.Fatal(err)
			}
		}
		effects = append(effects, result.Effects...)
	}
	accept(first)
	for range 1024 {
		if len(effects) == 0 {
			if stopped {
				return notices
			}
			event := receiveResource(t, r)
			if !r.ResourceValid(event) {
				continue
			}
			pending, err := r.SubmitResource(event, nil, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			accept(receiveResult(t, pending))
			continue
		}
		effect := effects[0]
		effects = effects[1:]
		var pending <-chan Result
		var err error
		switch effect.Name {
		case "notify":
			notices = append(notices, effect.Argument)
			stopped = stopped || stop != "" && strings.HasPrefix(effect.Argument, stop)
		case "resource.activate":
			err = r.Activate([]string{effect.Argument})
		case "resource.release":
			r.DiscardResources([]string{effect.Argument})
		case "schedule.callback":
			pending, err = r.Submit(effect.Argument, "", nil, r.Manifest().Config)
		case "event.dispatch":
			delivery := effect.Data.(EventDelivery)
			pending, err = r.SubmitEvent(effect.Argument, delivery.Listeners, map[string]any{"data": delivery.Data}, r.Manifest().Config, "")
		default:
			if !strings.HasPrefix(effect.Name, "command.") {
				t.Fatalf("unexpected startup effect: %+v", effect)
			}
			accept(submitManagerCommand(t, r, strings.TrimPrefix(effect.Name, "command."), effect.Argument))
		}
		if err != nil {
			t.Fatal(err)
		}
		if pending != nil {
			accept(receiveResult(t, pending))
		}
	}
	t.Fatal("startup exceeded 1024 deliveries")
	return nil
}

// TestManagerStartupInstallsBeforeInitAndReplaysCommand exercises an offline git installation and an own-init import.
func TestManagerStartupInstallsBeforeInitAndReplaysCommand(t *testing.T) {
	source, _ := managerGitFixture(t)
	module := `return {
	answer = 42,
	setup = function()
		wraith.commands.create("hello", function(ctx)
			wraith.notify("argument:" .. ctx.argument)
		end, "hello", { arguments = true })
	end,
}
`
	if err := os.WriteFile(filepath.Join(source, "plugin.lua"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	managerGit(t, source, "add", "plugin.lua")
	managerGit(t, source, "commit", "--quiet", "-m", "startup fixture")
	directory := t.TempDir()
	lockfile := filepath.Join(directory, "lock.json")
	r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
manager.setup({
	{
		name = "app",
		url = %q,
		main = "plugin",
		opts = {},
		cmd = "hello",
		init = function()
			assert(require("plugin").answer == 42)
			wraith.notify("initialized")
		end,
	},
}, { storage = { root = %q, lockfile = %q } })
assert(manager.status().starting)
assert(not manager.status().packages[1].managed)
wraith.commands.create("verify", function()
	assert(not manager.status().starting)
	assert(manager.status().packages[1].loaded)
end)
`, source, filepath.Join(directory, "packages"), lockfile))
	queued := submitManagerCommand(t, r, "hello", "original argument")
	if queued.Err != nil || queued.Manifest == nil {
		t.Fatalf("early command was not retained: %+v", queued)
	}
	if err := r.Acknowledge(queued.Revision, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lockfile); !os.IsNotExist(err) {
		t.Fatalf("configuration started storage before ready: %v", err)
	}
	pending, err := r.Submit("", "ready", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	notices := driveManagerStartup(t, r, receiveResult(t, pending), "argument:original argument")
	if !slices.Equal(notices, []string{"initialized", "argument:original argument"}) {
		t.Fatalf("startup initialization or replay repeated: %v", notices)
	}
	managerCommand(t, r, "verify", "")
}

// TestManagerStartupEagerReadyReplay catches listeners registered after the initial ready event.
func TestManagerStartupEagerReadyReplay(t *testing.T) {
	source, _ := managerGitFixture(t)
	module := `return {
	setup = function()
		wraith.events.on("ready", function()
			wraith.notify("eager ready")
		end)
	end,
}
`
	if err := os.WriteFile(filepath.Join(source, "plugin.lua"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	managerGit(t, source, "add", "plugin.lua")
	managerGit(t, source, "commit", "--quiet", "-m", "ready fixture")
	directory := t.TempDir()
	r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
manager.setup(
	{ {
		name = "app",
		url = %q,
		main = "plugin",
		lazy = false,
		opts = {},
	} },
	{ storage = { root = %q, lockfile = %q } }
)
wraith.commands.create("verify", function()
	assert(not manager.status().starting)
end)
`, source, filepath.Join(directory, "packages"), filepath.Join(directory, "lock.json")))
	pending, err := r.Submit("", "ready", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	if got := driveManagerStartup(t, r, receiveResult(t, pending), "eager ready"); !slices.Equal(got, []string{"eager ready"}) {
		t.Fatalf("ready replay: %v", got)
	}
	managerCommand(t, r, "verify", "")
}
