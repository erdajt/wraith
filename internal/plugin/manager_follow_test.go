package plugin

import (
	"fmt"
	"path/filepath"
	"testing"
)

// TestManagerFollowsAShippedPackagesRemoteWhenAsked declares a shipped package by the copy the release ships
// unless the configuration follows it, and then by its remote alone, so it is installed and locked like any other.
func TestManagerFollowsAShippedPackagesRemoteWhenAsked(t *testing.T) {
	source, _ := managerGitFixture(t)
	remote := filepath.Join(t.TempDir(), "kit.git")
	managerGit(t, source, "clone", "--quiet", "--bare", source, remote)
	for _, follow := range []string{`nil`, `{follow={"kit"}}`, `{follow=true}`} {
		t.Run(follow, func(t *testing.T) {
			options := managerOptions(t)
			options.Official = []OfficialPackage{{Name: "kit", Source: "file://" + remote, Directory: source, Module: "plugin"}}
			directory := t.TempDir()
			r := openManagerRuntime(t, fmt.Sprintf(`local manager=require("wraith.manager")
 manager.setup({}, {install={missing=false},shipped=%s,storage={root=%q,lockfile=%q}})
 wraith.commands.create("row",function()
  local row=manager.status().packages[1]
  wraith.notify(row.name..":"..row.source.kind..":"..row.state)
 end)
 wraith.commands.create("refuse",function()
  local ok,reason=pcall(require("wraith.manager.spec_official").declare,{}, {follow={"absent"}})
  assert(not ok and tostring(reason):find("wraith ships no package named absent",1,true),reason)
 end)`, follow, filepath.Join(directory, "packages"), filepath.Join(directory, "wraith-lock.json")), options)
			want := "kit:git:missing"
			if follow == "nil" {
				want = "kit:local:local"
			}
			result := managerCommand(t, r, "row", "")
			if len(result.Effects) != 1 {
				t.Fatalf("row: %+v", result)
			}
			if got := result.Effects[0].Argument; got != want {
				t.Fatalf("the shipped package reads %s, not %s", got, want)
			}
			managerCommand(t, r, "refuse", "")
		})
	}
}
