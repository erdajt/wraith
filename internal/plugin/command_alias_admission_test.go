package plugin

import (
	"maps"
	"reflect"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// commandAdmissionFixture loads real ownership and native command state for prospective registration tests.
func commandAdmissionFixture(t *testing.T) *engine {
	t.Helper()
	e, err := load(t.Context(), t.TempDir(), config.Default(), []string{"command.settings", "command.settings.appearance", "command.q"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.L.Close)
	t.Cleanup(e.services.close)
	t.Cleanup(e.surfaces.close)
	t.Cleanup(e.invocations.close)
	e.L.SetContext(t.Context())
	return e
}

// TestCommandAdmissionReservesHiddenIdentities keeps canonical and alias namespaces independent of visibility.
func TestCommandAdmissionReservesHiddenIdentities(t *testing.T) {
	e := commandAdmissionFixture(t)
	if err := e.L.DoString(`
wraith.commands.create("origin", function() end)
wraith.commands.create("reserved", function() end)
package.preload.cover = function()
	return {
		setup = function()
			wraith.commands.create("origin", function() end, "cover", { replace = true })
			wraith.commands.delete("reserved")
		end,
	}
end
`); err != nil {
		t.Fatal(err)
	}
	original := e.manifest.Commands[0]
	original.Aliases = []string{"Display", "reusable"}
	e.setOwnedCommand(original)
	if err := e.L.DoString(`
wraith.plugins.load("cover")
`); err != nil {
		t.Fatal(err)
	}

	before, serial, callbacks := e.cloneOwnership(), e.serial, len(e.functions)
	leases, actions := maps.Clone(e.surfaceOwners), maps.Clone(e.actions)

	for _, test := range []struct {
		name             string
		candidate        Command
		replace, allowed bool
	}{
		{"canonical reservation", Command{Name: "candidate", Aliases: []string{"origin"}}, true, false},
		{"tombstone reservation", Command{Name: "candidate", Aliases: []string{"reserved"}}, true, false},
		{"hidden alias to canonical", Command{Name: "reusable"}, true, false},
		{"hidden alias collision", Command{Name: "candidate", Aliases: []string{"Display"}}, false, false},
		{"explicit alias replacement", Command{Name: "candidate", Aliases: []string{"Display"}}, true, true},
		{"native alias collision", Command{Name: "candidate", Aliases: []string{"q"}}, false, false},
		{"native alias replacement", Command{Name: "candidate", Aliases: []string{"q"}}, true, true},
		{"self alias", Command{Name: "candidate", Aliases: []string{"candidate"}}, true, false},
		{"duplicate aliases", Command{Name: "candidate", Aliases: []string{"Display", "Display"}}, true, false},
		{"invalid canonical", Command{Name: "Candidate"}, false, false},
		{"invalid alias", Command{Name: "candidate", Aliases: []string{"Bad Alias"}}, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := e.validateCommandRegistration(test.candidate, test.replace)
			if (err == nil) != test.allowed {
				t.Fatalf("registration admission=%v, want allowed=%t", err, test.allowed)
			}
			if !reflect.DeepEqual(e.cloneOwnership(), before) || e.serial != serial || len(e.functions) != callbacks || !reflect.DeepEqual(e.surfaceOwners, leases) || !reflect.DeepEqual(e.actions, actions) {
				t.Fatal("prospective registration mutated live state")
			}
		})
	}
}

// TestCommandAdmissionChecksReplacementBeforeReclaim preserves duplicate checks while permitting hidden same-owner
// reuse.
func TestCommandAdmissionChecksReplacementBeforeReclaim(t *testing.T) {
	e := commandAdmissionFixture(t)
	if err := e.L.DoString(`
wraith.commands.create("probe", function() end)
package.preload.hider = function()
	return {
		setup = function()
			wraith.commands.delete("probe")
		end,
	}
end
`); err != nil {
		t.Fatal(err)
	}
	command := e.manifest.Commands[0]
	command.Aliases = []string{"Probe"}
	e.setOwnedCommand(command)
	candidate := Command{Name: "probe", Aliases: []string{"Probe"}}
	if err := e.validateCommandRegistration(candidate, false); err == nil {
		t.Fatal("sole-owner duplicate escaped replacement permission")
	}
	if err := e.validateCommandRegistration(candidate, true); err != nil {
		t.Fatalf("explicit same-owner replacement rejected: %v", err)
	}
	if err := e.validateCommandRegistration(Command{Name: "q"}, false); err == nil {
		t.Fatal("native replacement escaped permission")
	}

	if err := e.L.DoString(`
wraith.plugins.load("hider")
`); err != nil {
		t.Fatal(err)
	}
	if err := e.validateCommandRegistration(candidate, false); err != nil {
		t.Fatalf("hidden same-owner alias was not reclaimed: %v", err)
	}
}

// TestCommandAdmissionUsesProspectiveNativeParent grants child aliases only through visible final parent definitions.
func TestCommandAdmissionUsesProspectiveNativeParent(t *testing.T) {
	for _, parent := range []string{"native", "visible", "deleted"} {
		t.Run(parent, func(t *testing.T) {
			e := commandAdmissionFixture(t)
			if parent != "native" {
				if err := e.L.DoString(`
wraith.commands.create("settings", function() end, "settings", { replace = true })
`); err != nil {
					t.Fatal(err)
				}
			}
			if parent == "deleted" {
				if err := e.L.DoString(`
package.preload.hider = function()
	return {
		setup = function()
			wraith.commands.delete("settings")
		end,
	}
end
wraith.plugins.load("hider")
`); err != nil {
					t.Fatal(err)
				}
			}
			err := e.validateCommandRegistration(Command{Name: "candidate", Aliases: []string{"settings.custom"}}, false)
			if (err == nil) != (parent == "visible") {
				t.Fatalf("%s parent granted incorrect child permission: %v", parent, err)
			}
			if err := e.validateCommandRegistration(Command{Name: "settings", Aliases: []string{"settings.custom"}}, true); err != nil {
				t.Fatalf("candidate parent did not authorize its child: %v", err)
			}
			if err := e.validateCommandRegistration(Command{Name: "candidate", Aliases: []string{"settings.appearance"}}, true); err != nil {
				t.Fatalf("exact native child replacement rejected: %v", err)
			}
			if err := e.validateCommandRegistration(Command{Name: "candidate", Aliases: []string{"settings.custom"}}, true); parent != "visible" && err == nil {
				t.Fatal("replace bypassed an unavailable native parent")
			}
		})
	}
}
