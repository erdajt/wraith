package plugin

import "testing"

// TestAPackageComparesTwoTexts and reads what changed and how much, also where only the last line end differs.
func TestAPackageComparesTwoTexts(t *testing.T) {
	openTestRuntime(t, `
assert(wraith.capabilities.text_diff)
local function is(before, after, text, added, removed)
 local found = wraith.text.diff(before, after)
 assert(found.text == text and found.added == added and found.removed == removed, found.text)
end
is("one\ntwo\n", "one\n2\nthree\n", "@@ -1,2 +1,3 @@\n one\n-two\n+2\n+three", 2, 1)
is("same", "same", "", 0, 0)
is("", "new\n", "@@ -0,0 +1,1 @@\n+new", 1, 0)
is("end\n", "end", "@@ -1,1 +1,1 @@\n-end\n+end\n\\ no newline at end of file", 1, 1)
local long = ("x\n"):rep(2 ^ 19)
assert(wraith.text.diff(long, long).added == 0)
assert(not pcall(wraith.text.diff, long .. "x", ""))
assert(not pcall(wraith.text.diff, "only one"))`)
}
