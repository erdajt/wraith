package variables

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/shell"
)

func TestShellExpansionPreservesArgumentBytesWithoutEvaluatingValues(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ name, source, value, want string }{
		{"bare", "wraith::TARGET", "host.test", "host.test"},
		{"single quoted", "'wraith::TARGET'", "one' two", "one' two"},
		{"double quoted", `"wraith::TARGET"`, "one\" $HOME", "one\" $HOME"},
		{"url", "https://wraith::TARGET/path", "host.test", "https://host.test/path"},
		{"metacharacters", "wraith::TARGET", "$(touch marker); * | cat", "$(touch marker); * | cat"},
		{"digits before a redirect", "wraith::TARGET>&1", "8080", "8080"},
		{"keyword", "wraith::TARGET", "done", "done"},
		{"assignment before export", "x; X=wraith::TARGET export Y=1; printf '%s' $Y", "a b", "x1"},
		{"assignment", "X=wraith::TARGET; printf '%s' \"$X\"", "one two", "one two"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			snapshot := NewSnapshot([]Entry{{Name: "TARGET", Value: test.value}}, nil)
			input := "printf '%s' " + test.source
			if test.name == "assignment" {
				input = test.source
			}

			command, err := snapshot.Shell(input)
			if err != nil {
				t.Fatal(err)
			}

			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", command)
			cmd.Dir = t.TempDir()
			output, err := cmd.CombinedOutput()
			if err != nil || string(output) != test.want {
				t.Fatalf("argument changed: %q %v (command %q)", output, err, command)
			}

			if _, err = os.Stat(filepath.Join(cmd.Dir, "marker")); !os.IsNotExist(err) {
				t.Fatal("private value executed as shell syntax")
			}
		})
	}
}

func TestShellRejectsUnsupportedReferencePositions(t *testing.T) {
	t.Parallel()
	s := NewSnapshot([]Entry{{Name: "TARGET", Value: "value"}}, nil)

	for _, command := range []string{
		"wraith::TARGET --version",
		"printf '%s' wraith::UNKNOWN",
		"cat <<END\nwraith::TARGET\nEND",
		"cat <<wraith::TARGET\ntext\nwraith::TARGET",
		"printf '%s' ${wraith::TARGET}",
		"printf '%s' $((wraith::TARGET))",
		`printf '%s' "$(echo wraith::TARGET)"`,
		"printf '%s' ok # wraith::TARGET",
		"printf '%s' `echo wraith::TARGET`",
		"cat <(echo wraith::TARGET)",
		"cat {wraith::TARGET,b}",
		"cat wraith::TARGET/*",
		"cat ~/wraith::TARGET",
		"for x in wraith::TARGET; do echo $x; done",
		"case wraith::TARGET in a) ;; esac",
		"[[ -f wraith::TARGET ]]",
		"`echo wraith::TARGET` x",
		"[[ -f $(echo wraith::TARGET) ]]",
		"echo a >&wraith::TARGET made",
		"cat <&wraith::TARGET",
		"X=(wraith::TARGET)",
		"X[wraith::TARGET]=1",
		"X\\\nY=wraith::TARGET env",
	} {
		if got, err := s.Shell(command); err == nil {
			t.Errorf("accepted unsupported reference: %s -> %s", command, got)
		}
	}
}

func TestShellRedirectAndUnrelatedSyntaxRemainIntact(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "output file")
	s := NewSnapshot([]Entry{{Name: "OUTPUT", Value: path}}, nil)
	command, err := s.Shell("printf saved >wraith::OUTPUT && printf done")
	if err != nil {
		t.Fatal(err)
	}

	out, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", command).CombinedOutput()
	if err != nil || string(out) != "done" {
		t.Fatalf("redirect failed: %q %v", out, err)
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "saved" || strings.Contains(command, "wraith::") {
		t.Fatal("redirect did not use literal path")
	}
}

// TestAFilledInCommandHidesItsValues finds a value again in the command it was put into, and in one an older wraith
// wrote.
func TestAFilledInCommandHidesItsValues(t *testing.T) {
	for value, older := range map[string]string{"it's $ecret": `"it's \$ecret"`, "a`b'c": "\"a\\`b'c\"", `pa"ss'wd\`: `"pa\"ss'wd\\"`, "plain word": "'plain word'", "8080": "8080"} {
		s := NewSnapshot([]Entry{{Name: "T", Value: value}}, nil)
		command, err := s.Shell("echo wraith::T")
		if err != nil {
			t.Fatal(err)
		}
		if hidden := s.Redact(command); hidden != "echo 'wraith::T'" {
			t.Errorf("%q is seen in %s", value, hidden)
		}
		if hidden := s.Redact(older); strings.Trim(hidden, `"'`) != "wraith::T" {
			t.Errorf("%q is seen in %s", value, hidden)
		}
	}
}

// TestAValueNeverChangesWhatACommandIs puts values full of shell syntax into random commands. each command keeps its
// words, assignments and redirects, and the value is the text of the word it stands in.
func TestAValueNeverChangesWhatACommandIs(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	pieces := []string{" ", " ", " ", "x", "wraith::T", "wraith::T", "'wraith::T'", "\"wraith::T\"", "\"", "'", "`", "$(", ")", "(", ";", "\n", "&&", "|", ">", ">>", "2>", "<", "<<<", "A=", "export ", "#", "{", "}", ",", "\\", "\\\n", "$X", "=", "&", "if ", "then ", "fi", "~", "*"}
	values := []string{"8080", "a b", "'", "\"", "`touch x`", "$(touch x)", "; touch x", "> x", "\\", "# x", "{a,b}", "~", "*", "done", "-n", "A=1", "&", "!"}
	filled := 0
	for range 60000 {
		source := "x "
		for range 1 + random.Intn(9) {
			source += pieces[random.Intn(len(pieces))]
		}
		value := values[random.Intn(len(values))]
		command, err := NewSnapshot([]Entry{{Name: "T", Value: value}}, nil).Shell(source)
		if err != nil || command == source {
			continue
		}
		filled++
		before, err := shell.Parse(source)
		if err != nil {
			t.Fatal(err)
		}
		after, err := shell.Parse(command)
		if err != nil || shape(before, value) != shape(after, "") {
			t.Fatalf("%q with %q became %q: %v\n%s\n%s", source, value, command, err, shape(before, value), shape(after, ""))
		}
	}
	if filled < 3000 {
		t.Fatalf("only %d commands took a value", filled)
	}
}

// shape writes a command without positions, with value in place of the reference.
func shape(source shell.Source, value string) string {
	var out strings.Builder
	word := func(w shell.Word) {
		switch {
		case w.Text != nil:
			fmt.Fprintf(&out, "%q ", strings.ReplaceAll(*w.Text, "wraith::T", value))
		case w.Pattern != nil:
			fmt.Fprintf(&out, "~%q ", *w.Pattern)
		default:
			out.WriteString("? ")
		}
	}
	for _, c := range source.Commands {
		fmt.Fprintf(&out, "\n%t %t: ", source.Simple, c.Inner)
		for _, a := range c.Assignments {
			out.WriteString(a.Name + "=")
			if a.Value != nil {
				word(*a.Value)
			}
		}
		for _, w := range c.Words {
			word(w)
		}
		for _, r := range c.Redirects {
			out.WriteString(r.Op)
			word(r.Target)
		}
	}
	return out.String()
}
