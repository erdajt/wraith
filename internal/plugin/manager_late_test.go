package plugin

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestManagerPutsOffALateRepository installs the ready ones first, and the late one when it is alone.
func TestManagerPutsOffALateRepository(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	folder, sources := t.TempDir(), ""
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *late.git*) sleep 1.5;; esac\nexec '%s' \"$@\"\n", git)
	if err := os.WriteFile(filepath.Join(folder, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", folder+":"+os.Getenv("PATH"))
	for _, name := range []string{"late", "one", "two"} {
		source, _ := managerGitFixture(t)
		link := filepath.Join(folder, name+".git")
		if err := os.Symlink(source, link); err != nil {
			t.Fatal(err)
		}
		sources += fmt.Sprintf(`{name=%q,source={kind="git",url=%q},selector={kind="head"},pin=false},`, name, link)
	}
	directory := t.TempDir()
	r := openManagerRuntime(t, fmt.Sprintf(`local store=require("wraith.manager.store").new({%s},{root=%q,lockfile=%q})
local rounds=0
local function round()
 local id,names=store.plan_missing(nil,300)
 store.execute(id,nil,function(result)
  rounds=rounds+1
  assert(result.state=="installed" and not result.failures,result.error)
  local missing=table.concat(store.missing()," ")
  if rounds==1 then
   assert(#names==3 and result.late and missing=="late",missing)
   round()
  else
   assert(#names==1 and not result.late and missing=="",missing)
   assert(#store.recover().staging==0 and #store.recover().publication==0)
   wraith.notify("complete")
  end
 end)
end
round()`, sources, filepath.Join(directory, "data"), filepath.Join(directory, "lock.json")))
	runManagerResources(t, r)
}
