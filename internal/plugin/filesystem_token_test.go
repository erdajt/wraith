package plugin

import (
	"os"
	"path/filepath"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestATokenStandsForOneStateOfAFile reads a file whole with its token, which is the same through a link and another once
// anything about the file is.
func TestATokenStandsForOneStateOfAFile(t *testing.T) {
	L := filesystemFixture(t)
	root := L.GetGlobal("root").String()
	for name, data := range map[string]string{"file": "a\xff\x00\r\n", "large": string(make([]byte, 1<<20+1))} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("file", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}

	L.SetGlobal("chmod", L.NewFunction(func(L *lua.LState) int {
		if err := os.Chmod(L.CheckString(1), 0640); err != nil {
			t.Error(err)
		}
		return 0
	}))
	if err := L.DoString(`
local fs, file = wraith.fs, root .. "/file"
local read = fs.read(file, {token=true})
assert(read.data == "a\255\0\r\n" and read.next_offset == 5 and not read.truncated and read.path == file)
assert(#read.token > 0 and read.token == fs.read(file, {token=true}).token)
assert(read.token == fs.read(root .. "/link", {token=true}).token)
assert(fs.read(file).token == nil and fs.read(file, {token=false}).token == nil)

chmod(file)
local other = fs.read(file, {token=true}).token
assert(other ~= read.token)
fs.write(file, read.data, {overwrite=true, mode=416})
assert(fs.read(file, {token=true}).token ~= other)

assert(not pcall(fs.read, root .. "/large", {token=true}))
assert(not pcall(fs.read, root .. "/none", {token=true}))
assert(not pcall(fs.read, root, {token=true}))
assert(not pcall(fs.read, file, {token=true, offset=1}))
assert(not pcall(fs.read, file, {token=true, max_bytes=9}))
assert(not pcall(fs.read, file, {token=1}))`); err != nil {
		t.Fatal(err)
	}
}
