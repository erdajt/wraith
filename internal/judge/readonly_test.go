package judge

import "testing"

// TestReadOnlyClearsOnlyWhatPlainlyReads names a command read-only when every program in it is a known reader that
// writes nowhere, and leaves everything it cannot see through to the check.
func TestReadOnlyClearsOnlyWhatPlainlyReads(t *testing.T) {
	for _, command := range []string{
		"ls -la",
		"pwd",
		`[ -e "$HOME/hi" ] && echo yes || echo no`,
		"cat -n hi; wc -l hi",
		"cat /etc/os-release 2>/dev/null | head -n 3",
		"grep -rn 'needle' . 2>&1 | wc -l",
		"git status --short",
		"git log --oneline -5",
		"test -f wraith::TARGET && stat wraith::TARGET",
		"wc -l < notes.txt",
	} {
		if !ReadOnly(command) {
			t.Errorf("a command that only reads was not cleared: %s", command)
		}
	}
	for _, command := range []string{
		"",
		"rm -- hi",
		"ls; rm hi",
		"ls && touch seen",
		"echo hello > hi",
		"echo hello >> hi",
		"cat hi | tee copy",
		"cat $(which ls)",
		"cat `which ls`",
		"cat <(ls)",
		"LD_PRELOAD=./x.so ls",
		"$CMD -la",
		`"$(printf rm)" hi`,
		"ls ${X:-$(rm hi)}",
		"find . -delete",
		"sed -i s/a/b/ hi",
		"xargs rm < list",
		"env rm hi",
		"sh -c 'ls'",
		"git -c core.pager='rm hi' log",
		"git branch gone",
		"git diff --output=hi",
		"rg --pre ./run needle",
		"tree -o listing",
		"ls &",
		"if true; then ls; fi",
		"ls 2>errors",
		"cat <<EOF\nx\nEOF",
		"echo $'\\x41'",
		"sort -o hi hi",
		"curl http://example.test/",
		"sudo ls",
	} {
		if ReadOnly(command) {
			t.Errorf("a command that may do more than read was cleared: %s", command)
		}
	}
}
