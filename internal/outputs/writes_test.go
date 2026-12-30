package outputs

import (
	"slices"
	"strings"
	"testing"
)

// TestWritesListsTheFilesACommandNamesAsItsOutput reads redirections, tee and sed in place out of a command, also
// behind sudo and env, and lists neither a sed script nor anything the shell computes or a change of directory
// makes uncertain.
func TestWritesListsTheFilesACommandNamesAsItsOutput(t *testing.T) {
	for command, want := range map[string][]string{
		"cat > notes.txt <<'EOF'\nhello\nEOF":                           {"notes.txt"},
		"echo one >> a.log 2> /dev/null":                                {"a.log"},
		"printf x | tee -a out.txt 'two words.txt'":                     {"out.txt", "two words.txt"},
		"sed -i 's/a/b/' scan.go":                                       {"scan.go"},
		"sed -n 1,5p scan.go":                                           nil,
		"sed -ni.bak -e 1d scan.go other.go":                            {"scan.go", "other.go"},
		"sed -E --in-place=.orig -f fix.sed a.txt":                      {"a.txt"},
		"sed --expression 1d -i a.txt":                                  {"a.txt"},
		"echo x > ~other/f":                                             {"~other/f"},
		"env LC_ALL=C sed -i -e s/a/b/ x.txt":                           {"x.txt"},
		"echo 10.0.0.5 lab | sudo tee -a /etc/hosts":                    {"/etc/hosts"},
		"echo alias l=ls >> ~/.bashrc":                                  {"~/.bashrc"},
		"grep -r x . > \"$OUT\"":                                        nil,
		"make build &> build.log && cat build.log":                      {"build.log"},
		"cd sub && echo x > rel.txt && echo y > /abs/f":                 {"/abs/f"},
		"(make; make test) > build.log":                                 {"build.log"},
		"for f in a; do cat $f; done >> all.txt":                        {"all.txt"},
		"echo \"$(date > when.txt)\"":                                   {"when.txt"},
		"echo x > two\\ words.txt":                                      {"two words.txt"},
		"cat > f <<'EOF'\r\na\r\nEOF\r\n":                               {"f"},
		"cat > f <<'EOF'\nRUN $\\\nx\nEOF":                              {"f"},
		"printf 'a\r\n' > f":                                            {"f"},
		"cat > f <<'EOF'\n" + strings.Repeat("a line\n", 10000) + "EOF": {"f"},
		"echo " + strings.Repeat("a ", 5000) + "> f":                    {"f"},
		"ls -la":                nil,
		"echo x | tee - > \"\"": nil,
		"echo 'unclosed":        nil,
	} {
		if got := Writes(command, ""); !slices.Equal(got, want) {
			t.Errorf("%q writes %q, not %q", command, got, want)
		}
	}
	if got := Writes("cd sub; echo x | tee ~/a '~/b' > ~", "/home/x"); !slices.Equal(got, []string{"/home/x/a", "~/b", "/home/x"}) {
		t.Errorf("a home is filled in as %q", got)
	}
}
