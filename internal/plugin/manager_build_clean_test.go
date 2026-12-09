package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestManagerBuildsOutsideTheCheckoutCleansWhatNothingNamesAndTimesALoad follows one package through an install
// with a build, an update, a clean and a load: the checkout stays as git made it, the build has a directory of its
// own per commit, a failed build leaves the package installed, and clean keeps what the lock names and what the
// running session started with.
func TestManagerBuildsOutsideTheCheckoutCleansWhatNothingNamesAndTimesALoad(t *testing.T) {
	source, first := managerGitFixture(t)
	directory := t.TempDir()
	root, lockfile, refuse := filepath.Join(directory, "packages"), filepath.Join(directory, "wraith-lock.json"), filepath.Join(directory, "refuse")
	build := fmt.Sprintf(`[ ! -e %q ] && printf built > out.txt && printf %%s "$WRAITH_PACKAGE_DIR" > where.txt`, refuse)
	setup := fmt.Sprintf(`local manager=require("wraith.manager")
 manager.setup({{name="app",url=%q,main="plugin",config=function() end,lazy=true,build=%q}}, {install={missing=false},storage={root=%q,lockfile=%q}})
 wraith.commands.create("operation",function(ctx)
  if ctx.argument=="clean" then manager.clean() else manager[ctx.argument]({"app"}) end
  local timer
  timer=wraith.timer.start(5,function()
   local operation=manager.status().operation
   if operation and (operation.state=="installed" or operation.state=="cleaned" or operation.state=="failed" or operation.state=="cancelled") then
    wraith.resource.cancel(timer); wraith.resource.release(timer)
    local failed=operation.build_errors and operation.build_errors.app and "build failed" or "built"
    wraith.notify("done:"..operation.state..":"..failed..":"..tostring(operation.removed))
   end
  end,{repeat_ms=5})
 end,"operation",{arguments=true})
 wraith.commands.create("row",function()
  local row=manager.status().packages[1]
  wraith.notify(tostring(row.built)..":"..tostring(manager.build_dir("app"))..":"..tostring(row.load_order)..":"..type(row.own_ms))
 end)
 wraith.commands.create("use",function() manager.load("app") end)
 `, source, build, root, lockfile)
	r := openManagerRuntime(t, setup)
	operate := func(action string) string {
		t.Helper()
		managerCommand(t, r, "operation", action)
		manifest := r.Manifest()
		if err := r.Activate(manifest.Resources); err != nil {
			t.Fatal(err)
		}
		var said []string
		for {
			event := receiveResource(t, r)
			if !r.ResourceValid(event) {
				continue
			}
			pending, err := r.SubmitResource(event, nil, manifest.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			for _, effect := range result.Effects {
				switch effect.Name {
				case "resource.activate":
					if err := r.Activate([]string{effect.Argument}); err != nil {
						t.Fatal(err)
					}
				case "resource.release":
					r.DiscardResources([]string{effect.Argument})
				case "notify":
					said = append(said, effect.Argument)
				}
			}
			if len(said) > 0 && strings.HasPrefix(said[len(said)-1], "done:") {
				return strings.Join(said, "|")
			}
		}
	}
	row := func() string {
		t.Helper()
		result := managerCommand(t, r, "row", "")
		if len(result.Effects) != 1 {
			t.Fatalf("row: %+v", result)
		}
		return result.Effects[0].Argument
	}
	output := func(commit string) string { return filepath.Join(root, "builds", "app", commit) }
	checkout := func(commit string) string { return filepath.Join(root, "objects", "app", commit) }
	read := func(path string) string {
		data, _ := os.ReadFile(path)
		return string(data)
	}

	if said := operate("install"); !strings.Contains(said, "installed:built") {
		t.Fatalf("install with a build: %s", said)
	}
	entries, _ := os.ReadDir(checkout(first))
	if read(filepath.Join(output(first), "out.txt")) != "built" || read(filepath.Join(output(first), "where.txt")) != checkout(first) || len(entries) != 2 {
		t.Fatalf("the build did not run beside the checkout, or wrote into it: %q %q %d", read(filepath.Join(output(first), "out.txt")), read(filepath.Join(output(first), "where.txt")), len(entries))
	}
	if got := row(); got != "true:"+output(first)+":nil:nil" {
		t.Fatalf("a built package's row: %s", got)
	}

	if err := os.WriteFile(filepath.Join(source, "plugin.lua"), []byte("return { answer = 43 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	managerGit(t, source, "commit", "--quiet", "-am", "second")
	second := managerGit(t, source, "rev-parse", "HEAD")
	if err := os.WriteFile(refuse, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if said := operate("update"); !strings.Contains(said, "installed:build failed") || !strings.Contains(said, "build of app failed") {
		t.Fatalf("an update whose build fails stays installed and says so: %s", said)
	}
	if got := row(); got != "false:nil:nil:nil" {
		t.Fatalf("an unbuilt package's row: %s", got)
	}
	if err := os.Remove(refuse); err != nil {
		t.Fatal(err)
	}
	if said := operate("build"); !strings.Contains(said, "installed:built") || read(filepath.Join(output(second), "out.txt")) != "built" {
		t.Fatalf("build on request: %s", said)
	}

	if said := operate("clean"); !strings.Contains(said, "cleaned:built:0") {
		t.Fatalf("clean removed the checkout this session started with: %s", said)
	}
	r = openManagerRuntime(t, setup)
	if said := operate("clean"); !strings.Contains(said, "cleaned:built:2") {
		t.Fatalf("clean after a reload: %s", said)
	}
	for _, gone := range []string{checkout(first), output(first)} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("clean kept %s: %v", gone, err)
		}
	}
	for _, kept := range []string{checkout(second), filepath.Join(output(second), "out.txt")} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("clean removed what the lock names: %v", err)
		}
	}

	managerCommand(t, r, "use", "")
	if got := row(); got != "true:"+output(second)+":1:number" {
		t.Fatalf("a loaded package's row carries no timing: %s", got)
	}
}
