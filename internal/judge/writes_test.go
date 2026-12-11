package judge

import (
	"slices"
	"testing"
)

// TestWritesListsTheFilesACommandNamesAsItsOutput reads redirections, tee and sed in place out of a command,
// and lists nothing the shell computes or that a change of directory makes uncertain.
func TestWritesListsTheFilesACommandNamesAsItsOutput(t *testing.T) {
	for command, want := range map[string][]string{
		"cat > notes.txt <<'EOF'\nhello\nEOF":           {"notes.txt"},
		"echo one >> a.log 2> /dev/null":                {"a.log"},
		"printf x | tee -a out.txt 'two words.txt'":     {"out.txt", "two words.txt"},
		"sed -i 's/a/b/' scan.go":                       {"s/a/b/", "scan.go"},
		"sed -n 1,5p scan.go":                           nil,
		"sed -ni.bak -e 1d scan.go":                     {"1d", "scan.go"},
		"grep -r x . > \"$OUT\"":                        nil,
		"make build &> build.log && cat build.log":      {"build.log"},
		"cd sub && echo x > rel.txt && echo y > /abs/f": {"/abs/f"},
		"ls -la":         nil,
		"echo 'unclosed": nil,
	} {
		if got := Writes(command); !slices.Equal(got, want) {
			t.Errorf("%q writes %q, not %q", command, got, want)
		}
	}
}
