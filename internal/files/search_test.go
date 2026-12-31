package files

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// tree makes files in a folder of its own, away from the git settings of whoever runs the test.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	for name, text := range files {
		if below, ok := strings.CutPrefix(name, "HOME/"); ok {
			put(t, filepath.Join(home, below), text)
			continue
		}
		put(t, filepath.Join(root, name), text)
	}
	return root
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// find runs a query with nothing secret and nothing private, unless it says so.
func find(t *testing.T, q Query) Result {
	t.Helper()
	if q.Secret == nil {
		q.Secret = func(string) string { return "" }
	}
	if q.Redact == nil {
		q.Redact = func(text string) string { return text }
	}
	if q.Limit == 0 {
		q.Limit = 1000
	}
	if err := q.Prepare(); err != nil {
		t.Fatal(err)
	}
	found, err := Search(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestGlobs(t *testing.T) {
	for pattern, c := range map[string]struct{ yes, no string }{
		"*.go":              {"a.go b/c.go", "a.gos b.go/c"},
		"src/*.go":          {"src/a.go", "src/b/a.go a/src/a.go"},
		"{src/**,a1.go}":    {"src/b/c.go a1.go", "a2.go"},
		"n[[:digit:]].go":   {"n1.go", "na.go n:.go"},
		"x/a[[:punct:]]b":   {"x/a.b", "x/a/b"},
		"x/a[+-9]b":         {"x/a+b x/a1b", "x/a/b"},
		"x/a[/]b":           {"", "x/a/b x/ab"},
		"x/a[^[:alpha:]]b":  {"x/a1b", "x/a/b x/acb"},
		"/*.md":             {"a.md", "src/a.md"},
		"src/**/*.{ts,tsx}": {"src/a.ts src/b/c/a.tsx", "a.ts src/a.js"},
		"**/test/*":         {"test/a b/test/a", "test/b/a tests/a"},
		"docs/**":           {"docs/a docs/b/c", "docs adocs/a"},
		"a?[0-9][!x].md":    {"ab1y.md", "a/1y.md ab1x.md abcy.md"},
		`\*.[]-]`:           {"*.] *.-", "a.]"},
		"./main.go":         {"main.go", "cmd/main.go"},
		".github/*.yml":     {".github/ci.yml", "github/ci.yml"},
	} {
		glob, err := Compile(pattern)
		if err != nil {
			t.Fatal(pattern, err)
		}
		for _, path := range strings.Fields(c.yes) {
			if !glob.Match(path) {
				t.Errorf("%s does not match %s", pattern, path)
			}
		}
		for _, path := range strings.Fields(c.no) {
			if glob.Match(path) {
				t.Errorf("%s matches %s", pattern, path)
			}
		}
	}
	for _, pattern := range []string{"", "[a", "{a", `a\`, "[[:digits:]]"} {
		if _, err := Compile(pattern); err == nil {
			t.Errorf("%q is taken for a glob", pattern)
		}
	}
}

// TestSearchLeavesOutWhatGitDoes compares the files found in a repository with those git itself names.
func TestSearchLeavesOutWhatGitDoes(t *testing.T) {
	made := map[string]string{
		"HOME/.gitconfig": "[user]\n\tname = x\n[core]\n\texcludesFile = ~/mine\n",
		"HOME/mine":       "*.swp\n",
		".gitignore":      "# built\n*.log\n!keep.log\n/out\nbuild/\ndeep/**/gen\ntmp/*\n!tmp/kept\n\\#odd\nspace\\ \nweb/*.map\nno[pe\nn[[:digit:]]\nx/***/y\nback\\\\  \n",
		"a.log":           "", "keep.log": "", "b/x.log": "", "b/keep.log": "",
		"out/a": "", "b/out/a": "", "build/a": "", "b/build/a": "", "c/build": "",
		"deep/gen": "", "deep/a/b/gen/x": "", "deep/a/b/gone": "", "tmp/a": "", "tmp/kept": "", "tmp/b/kept": "",
		"#odd": "", "space ": "", "web/a.map": "", "web/b/a.map": "", "a.swp": "", "mine.txt": "", ".github/ci.yml": "",
		"n1": "", "na": "", "x/y": "", "x/a/b/y": "", "x/a/z": "", `back\`: "", `back\ `: "",
		"b/.gitignore": "!x.log\n*.txt\n/only\n", "b/a.txt": "", "b/only": "", "b/c/only": "", "b/build/keep.log": "",
		"list/.gitignore": "*\n!*/\n!*.go\n!.gitignore\n", "list/a.go": "", "list/a.c": "", "list/in/b.go": "", "list/in/b.c": "",
	}
	root := tree(t, made)
	git := func(arguments ...string) string {
		out, err := exec.Command("git", append([]string{"-C", root}, arguments...)...).Output()
		if err != nil {
			t.Skip("git is not here: ", err)
		}
		return string(out)
	}
	git("init", "-q")
	put(t, filepath.Join(root, ".git", "info", "exclude"), "mine.txt\n")

	for _, folder := range []string{"", "b", "deep/a", "list/in", "web"} {
		want := strings.Split(strings.TrimSuffix(git("-C", filepath.Join(root, folder), "ls-files", "-z", "--others", "--exclude-standard"), "\x00"), "\x00")
		got := find(t, Query{Path: filepath.Join(root, folder)}).Files
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("in %q\n got %q\nwant %q", folder, got, want)
		}
	}
	for folder, want := range map[string]int{"build": 1, "tmp": 3, "out": 1} {
		if got := find(t, Query{Path: filepath.Join(root, folder)}).Files; len(got) != want {
			t.Errorf("%s was asked for and holds %q", folder, got)
		}
	}
	if got := find(t, Query{Path: root, Ignored: true}).Files; len(got) != len(made)-2 || slices.ContainsFunc(got, func(name string) bool { return strings.HasPrefix(name, ".git/") }) {
		t.Errorf("with what is ignored: %d %q", len(got), got)
	}
}

// TestSearchWorksWithoutARepository keeps to the ignore files it goes past, and not to one of a folder above.
func TestSearchWorksWithoutARepository(t *testing.T) {
	root := tree(t, map[string]string{".gitignore": "*.txt\n", "in/.gitignore": "*.log\n", "in/a.log": "", "in/a.txt": "", "in/b.go": ""})
	if got := find(t, Query{Path: root}).Files; !slices.Equal(got, []string{".gitignore", "in/.gitignore", "in/b.go"}) {
		t.Errorf("from above: %q", got)
	}
	if got := find(t, Query{Path: filepath.Join(root, "in")}).Files; !slices.Equal(got, []string{".gitignore", "a.txt", "b.go"}) {
		t.Errorf("from inside: %q", got)
	}
}

// TestSearchKeepsRepositoriesApart holds each to its own rules, and searches a folder that hides itself when it is named.
func TestSearchKeepsRepositoriesApart(t *testing.T) {
	root := tree(t, map[string]string{
		".git/HEAD": "", ".gitignore": "*.txt\n", "a.txt": "", "in/.git/HEAD": "", "in/.git/info/exclude": "b\n", "in/a.txt": "", "in/b": "",
		"cache/.gitignore": "*\n", "cache/a": "", "cache/b/c": "",
	})
	for folder, want := range map[string][]string{"": {".gitignore", "in/a.txt"}, "in": {"a.txt"}, "cache": {".gitignore", "a", "b/c"}} {
		if got := find(t, Query{Path: filepath.Join(root, folder)}).Files; !slices.Equal(got, want) {
			t.Errorf("in %q: %q", folder, got)
		}
	}
}

// TestSearchFindsLines with what is around them, in the order of the paths, whatever a page holds.
func TestSearchFindsLines(t *testing.T) {
	root := tree(t, map[string]string{
		"a.go": "one\r\nTwo\r\nthree\r\n", "b/a.go": "two\ntwo\nfour\n", "b.txt": "two", "bin": "two\x00",
		"wide": strings.Repeat("é", 4000) + "two" + strings.Repeat("ü", 4000), "large": strings.Repeat("two\n", 1<<20+1),
	})
	if err := os.Symlink(filepath.Join(root, "b.txt"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	found := find(t, Query{Path: root, Pattern: "^two$", IgnoreCase: true, Files: "*.go", Context: 1})
	want := []Match{
		{"a.go", 2, "Two", []string{"one"}, []string{"three"}},
		{"b/a.go", 1, "two", nil, []string{"two"}},
		{"b/a.go", 2, "two", []string{"two"}, []string{"four"}},
	}
	if !reflect.DeepEqual(found.Matches, want) {
		t.Errorf("found %v", found.Matches)
	}

	all := find(t, Query{Path: root, Pattern: "two"})
	if len(all.Matches) != 4 || all.Skipped != 1 || all.Truncated != "" || all.Next != 0 {
		t.Errorf("found %d, passed over %d, %q", len(all.Matches), all.Skipped, all.Truncated)
	}
	if wide := all.Matches[3].Text; !strings.Contains(wide, "étwoü") || len(wide) > longestLine+16 || !strings.HasPrefix(wide, "… é") || !strings.HasSuffix(wide, "ü …") {
		t.Errorf("a long line is %q", wide)
	}

	var paged []Match
	for offset, pages := 0, 0; pages == 0 || offset > 0; pages++ {
		page := find(t, Query{Path: root, Pattern: "two", Offset: offset, Limit: 3})
		paged, offset = append(paged, page.Matches...), page.Next
		if pages == 0 && (page.Truncated != "limit" || offset != 3) || pages > 1 {
			t.Fatalf("page %d ends at %d by %q", pages, offset, page.Truncated)
		}
	}
	if fmt.Sprint(paged) != fmt.Sprint(all.Matches) {
		t.Errorf("in pages %v", paged)
	}
	if one := find(t, Query{Path: filepath.Join(root, "b", "a.go"), Pattern: "four"}); len(one.Matches) != 1 || one.Matches[0].Path != "a.go" {
		t.Errorf("in one file %v", one)
	}
}

func TestSearchPutsTheNewestFirst(t *testing.T) {
	root := tree(t, map[string]string{"a": "", "b": "", "c": ""})
	for name, age := range map[string]time.Duration{"a": time.Hour, "b": time.Minute, "c": 2 * time.Hour} {
		at := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(root, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	if found := find(t, Query{Path: root, Newest: true, Limit: 2}); !slices.Equal(found.Files, []string{"b", "a"}) || found.Next != 2 {
		t.Errorf("found %+v", found)
	}
}

// TestSearchKeepsWhatIsPrivate out of what is found, compared and counted, in names and across a cut as well.
func TestSearchKeepsWhatIsPrivate(t *testing.T) {
	line := strings.Repeat("a", 600) + "hunter2 end"
	root := tree(t, map[string]string{"a": line, "hunter2.txt": "x", "kept/key": "end", "near/b": "end", "near/key": "end"})
	secret := func(path string) string {
		switch filepath.Base(path) {
		case "kept", "key":
			return "in"
		case "b":
			return ""
		}
		return "above"
	}
	redact := func(text string) string { return strings.ReplaceAll(text, "hunter2", "wraith::PASS") }

	for pattern, want := range map[string]int{"hunter": 0, "hunter2 end": 0, "a.{7} end": 0, "wraith::PASS": 1, "end": 2} {
		found := find(t, Query{Path: root, Pattern: pattern, Secret: secret, Redact: redact})
		if len(found.Matches) != want || strings.Contains(fmt.Sprint(found), "hunter") {
			t.Errorf("%s finds %v", pattern, found.Matches)
		}
	}
	for glob, want := range map[string]int{"hunt*": 0, "wraith::PASS.*": 1, "key": 0} {
		if found := find(t, Query{Path: root, Files: glob, Secret: secret, Redact: redact}); len(found.Files) != want {
			t.Errorf("%s finds %v", glob, found.Files)
		}
	}
	if cut := shorten(redact(line), 0); strings.Contains(cut, "hunter") {
		t.Errorf("the cut leaves %q", cut)
	}

	q := Query{Path: filepath.Join(root, "kept"), Secret: secret, Redact: redact, Limit: 1}
	if _, err := Search(context.Background(), q); err == nil {
		t.Error("a secret folder is searched when it is named")
	}
}

// TestSearchEnds when it is cancelled, and says so when its time is over.
func TestSearchEnds(t *testing.T) {
	root := tree(t, map[string]string{"a": "x", "b": "x", "c": "x"})
	ctx, cancel := context.WithCancel(context.Background())
	q := Query{Path: root, Pattern: "x", Limit: 10, Secret: func(string) string { return "" }, Redact: func(text string) string { cancel(); return text }}
	if err := q.Prepare(); err != nil {
		t.Fatal(err)
	}
	if _, err := Search(ctx, q); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled search returns %v", err)
	}

	ctx, cancel = context.WithDeadline(context.Background(), time.Now())
	defer cancel()
	if found, err := Search(ctx, q); err != nil || found.Truncated != "time" {
		t.Errorf("a search without time returns %+v, %v", found, err)
	}
}

// BenchmarkSearch goes through 10,000 files of 11 KiB with an ignore file, and a private value to hide.
func BenchmarkSearch(b *testing.B) {
	root := b.TempDir()
	text := strings.Repeat("func (a *App) handle() { return nil } // a line\n", 230) + "needle here\n"
	for i := range 10_000 {
		folder := filepath.Join(root, fmt.Sprintf("d%d/e%d", i%20, i%200))
		if i < 200 {
			if err := os.MkdirAll(folder, 0o755); err != nil {
				b.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("f%d.go", i)), []byte(text), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	ignore := "*.log\nbuild/\n/out\n*.o\ncoverage*\nnode_modules\n**/gen/*.go\n"
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(ignore), 0o644); err != nil {
		b.Fatal(err)
	}
	hide := strings.NewReplacer("a private value", "wraith::A", "another value", "wraith::B").Replace

	for name, pattern := range map[string]string{"names": "", "lines": `needle\d`, "words": `[a-z]+ her[e]`} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				q := Query{Path: root, Pattern: pattern, Limit: 1000, Secret: func(string) string { return "" }, Redact: hide}
				if err := q.Prepare(); err != nil {
					b.Fatal(err)
				}
				if _, err := Search(context.Background(), q); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
