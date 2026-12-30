package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// TestALockLastsAsLongAsItsFunction returns what the function returns, gives the lock back after one that fails, and
// calls nothing while another program holds it.
func TestALockLastsAsLongAsItsFunction(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".lock")
	openTestRuntime(t, fmt.Sprintf(`
local path = %q
local function held() return pcall(wraith.fs.lock, path, function() return "in" end) end
local one, none, three = wraith.fs.lock(path, function()
 local good, why = held()
 assert(not good and tostring(why):find("another program holds the lock"), tostring(why))
 return 1, nil, 3
end)
assert(one == 1 and none == nil and three == 3)
local good, why = pcall(wraith.fs.lock, path, function() error("inside") end)
assert(not good and tostring(why):find("inside"), tostring(why))
assert(select(2, held()) == "in")
assert(wraith.text.hash("abc") == "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")`, path))

	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal("the lock outlived its function")
	}
	openTestRuntime(t, fmt.Sprintf(`
local good, why = pcall(wraith.fs.lock, %q, function() error("called") end)
assert(not good and tostring(why):find("another program holds the lock"), tostring(why))`, path))
}
