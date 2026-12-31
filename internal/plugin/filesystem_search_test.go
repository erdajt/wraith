package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestAsyncSearchFindsNothingPrivate looks through the folder wraith is configured in and one with a hidden text.
func TestAsyncSearchFindsNothingPrivate(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{"b.txt": "x\nkey is hunter2 now\n", "a.go": "key\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := openTestRuntime(t, fmt.Sprintf(`
wraith.standins.hide({ { name = "PASS", text = "hunter2" } })
assert(wraith.standins.redact("is hunter2") == "is wraith::PASS")
for _, wrong in ipairs({ { limit = 0 }, { context = 11 }, { sort = "size" }, { pattern = "(" }, { files = "[" }, { depth = 1 }, { offset = -1 } }) do
 assert(not pcall(wraith.fs.search_async, %[1]q, wrong, function() end))
end
local function search(path, options, done)
 wraith.fs.search_async(path, options, function(ctx)
  assert(ctx.data.state == "completed", ctx.data.error)
  wraith.notify(done(ctx.data.result))
 end)
end
search(%[1]q, { pattern = "KEY", ignore_case = true, limit = 1 }, function(result)
 return result.matches[1].path .. result.matches[1].line .. result.truncated .. result.next_offset
end)
search(%[1]q, { pattern = "is .*", files = "*.txt", context = 1 }, function(result)
 return result.matches[1].before[1] .. result.matches[1].text .. #result.matches[1].after
end)
search(%[1]q, { pattern = "hunter" }, function(result) return "private " .. #result.matches end)
local config = wraith.paths.stdpath("config")
wraith.fs.write(config .. "/config.yaml", "api_key: x")
search(config, nil, function(result) return table.concat(result.files, " ") end)
`, root))
	if err := r.Activate(r.Manifest().Resources); err != nil {
		t.Fatal(err)
	}

	said := map[string]bool{}
	for range 4 {
		pending, err := r.SubmitResource(receiveResource(t, r), nil, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		got := receiveResult(t, pending)
		if got.Err != nil || len(got.Effects) != 1 {
			t.Fatalf("the callback: %+v", got)
		}
		said[got.Effects[0].Argument] = true
	}
	for _, want := range []string{"a.go1limit1", "xkey is wraith::PASS now0", "private 0", "init.lua"} {
		if !said[want] {
			t.Errorf("%q is missing from %v", want, said)
		}
	}
}
