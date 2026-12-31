package contextual

import (
	"slices"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// TestLiteralsAreWholeValues keeps the exact values of a text whole, and takes no part of a word or of a path for one.
func TestLiteralsAreWholeValues(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"pass/fail, 70/100, and/or, 3 / 4, 1.5/2.0, http/1.1, // note", nil},
		{"see internal/ui/settings.go:168: it is there", []string{"internal/ui/settings.go:168"}},
		{"internal/ui/settings.go:168:func main() {", []string{"internal/ui/settings.go:168"}},
		{"/srv/app/main.go:16:2: undefined: x", []string{"/srv/app/main.go:16:2"}},
		{"./run/it ../lib .github/workflows $HOME/.config/x github.com/a/b", []string{"./run/it", "../lib", ".github/workflows", "$HOME/.config/x", "github.com/a/b"}},
		{`open "/etc/hosts", (~/notes.md) or PATH=/usr/bin:/bin, then [/srv/x]. In /var/log.`, []string{"/etc/hosts", "~/notes.md", "/usr/bin:/bin", "/srv/x", "/var/log"}},
		{`C:\Users\me and D:/games, but "main:\n" is no drive`, []string{`C:\Users\me`, "D:/games"}},
		{"10.0.0.7 10.0.0.7:8443 10.0.0.0/24 10.0.0.7:80/app localhost:8080/api", []string{"10.0.0.7", "10.0.0.7:8443", "10.0.0.0/24", "10.0.0.7:80/app", "localhost:8080/api"}},
		{"https://a.example/b/c.html?x=1 postgres://db.example/main CVE-2024-12345", []string{"https://a.example/b/c.html?x=1", "postgres://db.example/main", "CVE-2024-12345"}},
		{"wraith::ROOT/app/main.go wraith::HOST:8080 `curl --head pass/fail`", []string{"wraith::ROOT/app/main.go", "wraith::HOST:8080", "`curl --head pass/fail`"}},
		{"/backups/db.sql-2024-12-31.gz\n/backups/db.sql-2024-old\n", []string{"/backups/db.sql-2024-12-31.gz", "/backups/db.sql-2024-old"}},
	} {
		if got := literalsOf(c.text); !slices.Equal(got, c.want) {
			t.Errorf("%q gave %q", c.text, got)
		}
	}
}

// TestLiteralsOfASearchNameEachFileOnce takes the path of the lines grep prints around a match, not their numbers.
func TestLiteralsOfASearchNameEachFileOnce(t *testing.T) {
	text := "internal/ui/view.go-17-\n" +
		"internal/ui/view.go-18-// note\n" +
		"internal/ui/view.go-19-func draw() {\n" +
		"internal/ui/view.go:20:\treturn\n" +
		"internal/ui/view.go-21-}\n" +
		"/srv/Makefile-3-\tgo test\n"
	if got := unique(literalsOf(text)); !slices.Equal(got, []string{"internal/ui/view.go", "internal/ui/view.go:20", "/srv/Makefile"}) {
		t.Fatalf("got %q", got)
	}
}

// TestLiteralsOfACallAreItsDecodedValues reads the arguments of a call and not the json they are written in, for a call
// kept beside the text and for one written in it.
func TestLiteralsOfACallAreItsDecodedValues(t *testing.T) {
	arguments := `{"path":"internal/ui/view.go","new_string":"case a:\n\treturn b\\n\ndefault:\n\tlook in /srv/x"}`
	want := []string{"internal/ui/view.go", "/srv/x"}
	call := session.Message{Role: "assistant", Content: "looking", Call: &session.Call{Name: "edit", Arguments: []byte(arguments)}}
	for _, m := range []session.Message{call, {Role: "assistant", Content: Put(call)}} {
		if got := literals(m); !slices.Equal(got, want) {
			t.Errorf("got %q", got)
		}
	}
}
