package files

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/regexutil"
	"golang.org/x/sys/unix"
)

const (
	mostFiles   = 100_000
	largestFile = 4 << 20
	largestText = 256 << 10
	longestLine = 512
	workers     = 8
)

// Query is what to look for below a path. without a pattern the files themselves are what is found.
type Query struct {
	Path          string
	Files         string
	Pattern       string
	IgnoreCase    bool
	Context       int
	Newest        bool
	Offset, Limit int
	Ignored       bool
	// Secret tells where a path leads to: "in" what nobody is shown, "above" it, or "" for neither.
	Secret func(path string) string
	// Redact puts references in place of private values, before anything is compared, counted or cut.
	Redact func(text string) string

	glob    *Glob
	pattern *regexp.Regexp
}

// Match is a line that was looked for, with those around it.
type Match struct {
	Path          string
	Line          int
	Text          string
	Before, After []string
}

// Result is one page of what was found, with paths from the folder that was searched.
type Result struct {
	Files   []string
	Matches []Match
	// Next is where the page after this one starts, or 0 when nothing more is known of.
	Next int
	// Truncated names what ended the search early: limit, bytes, files or time.
	Truncated string
	// Skipped counts files and folders that could not be read or are too large.
	Skipped int
}

type entry struct {
	path, shown string
	modified    int64
}

// Prepare reads the patterns of a query, so that a wrong one is known before the search.
func (q *Query) Prepare() error {
	if q.Files != "" {
		glob, err := Compile(q.Files)
		if err != nil {
			return err
		}
		q.glob = &glob
	}
	if q.Pattern == "" {
		return nil
	}
	expression := q.Pattern
	if q.IgnoreCase {
		expression = "(?i)" + expression
	}
	if _, err := syntax.Parse(expression, syntax.Perl); err != nil {
		return err
	}
	if _, err := regexutil.Size(expression); err != nil {
		return err
	}
	pattern, err := regexp.Compile(expression)
	q.pattern = pattern
	return err
}

// Search answers a prepared query. when the time of its context runs out it returns what was found until then.
func Search(ctx context.Context, q Query) (Result, error) {
	root, err := filepath.EvalSymlinks(q.Path)
	if err != nil {
		return Result{}, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return Result{}, err
	}
	kept := q.Secret(root)
	if kept == "in" {
		return Result{}, errors.New("nobody is shown what is kept there")
	}

	w := walk{Query: q, ctx: ctx, root: root}
	switch {
	case info.Mode().IsRegular():
		w.found = []entry{{path: root, shown: q.Redact(filepath.Base(root))}}
	case !info.IsDir():
		return Result{}, errors.New("neither a file nor a folder")
	default:
		var rules *scope
		if !q.Ignored {
			rules = around(root)
		}
		if err := w.folder(root, rules, kept == "above"); err != nil {
			return Result{}, err
		}
	}
	if q.Newest {
		slices.SortStableFunc(w.found, func(a, b entry) int {
			return int(max(-1, min(1, b.modified-a.modified)))
		})
	}

	result := Result{Truncated: w.truncated, Skipped: w.skipped}
	if q.pattern == nil {
		result.list(w.found, q)
	} else if ctx.Err() == nil {
		result.search(ctx, w.found, q)
	}
	if err := ctx.Err(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return Result{}, err
	}
	return result, nil
}

// walk collects the files of a query in the order of their paths.
type walk struct {
	Query
	ctx       context.Context
	root      string
	found     []entry
	seen      int
	skipped   int
	truncated string
}

// folder goes through one folder and those in it. near says that something secret is somewhere below.
func (w *walk) folder(path string, rules *scope, near bool) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		if path == w.root {
			return err
		}
		w.skipped++
		return nil
	}
	if !w.Ignored {
		rules = w.rules(path, entries, rules)
	}

	for _, e := range entries {
		if w.ctx.Err() != nil {
			w.truncated = "time"
		}
		if w.truncated != "" {
			return nil
		}
		child := filepath.Join(path, e.Name())
		if e.Name() == ".git" || !e.IsDir() && !e.Type().IsRegular() || rules.ignores(child, e.IsDir()) {
			continue
		}
		kept := ""
		if near {
			if kept = w.Secret(child); kept == "in" {
				continue
			}
		}
		if e.IsDir() {
			w.folder(child, rules, kept == "above")
			continue
		}

		if w.seen++; w.seen > mostFiles {
			w.truncated = "files"
			return nil
		}
		shown := w.Redact(strings.TrimPrefix(child[len(w.root):], "/"))
		if w.glob != nil && !w.glob.Match(shown) {
			continue
		}
		one := entry{path: child, shown: shown}
		if w.Newest {
			info, err := e.Info()
			if err != nil {
				continue
			}
			one.modified = info.ModTime().UnixNano()
		}
		w.found = append(w.found, one)
	}
	return nil
}

// rules adds those of a folder to the ones around it. a repository in another one has only its own, and a folder that
// leaves out all it holds is searched all the same when it is the one asked for.
func (w *walk) rules(path string, entries []os.DirEntry, outer *scope) *scope {
	if path != w.root && slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == ".git" }) {
		outer = repository(path)
	}
	if !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == ".gitignore" && e.Type().IsRegular() }) {
		return outer
	}
	rules := outer.within(path, filepath.Join(path, ".gitignore"))
	if path == w.root && rules.ignores(filepath.Join(path, "\x01"), false) && !slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return e.Name() != ".git" && e.Name() != ".gitignore" && !rules.ignores(filepath.Join(path, e.Name()), e.IsDir())
	}) {
		return outer
	}
	return rules
}

// ends closes a page before the next thing found when it has no room for it.
func (r *Result) ends(count, bytes int, q Query) bool {
	switch {
	case count == q.Limit:
		r.Truncated = "limit"
	case bytes > largestText && count > 0:
		r.Truncated = "bytes"
	default:
		return false
	}
	r.Next = q.Offset + count
	return true
}

func (r *Result) list(found []entry, q Query) {
	bytes := 0
	for _, one := range found[min(q.Offset, len(found)):] {
		name := strings.ToValidUTF8(one.shown, "�")
		if bytes += len(name); r.ends(len(r.Files), bytes, q) {
			return
		}
		r.Files = append(r.Files, name)
	}
}

type searched struct {
	matches []Match
	skipped bool
}

// search looks into several files at once and takes what they hold in their order, so a page is the same every time.
func (r *Result) search(ctx context.Context, found []entry, q Query) {
	ctx, stop := context.WithCancel(ctx)
	type job struct {
		entry
		done chan searched
	}
	jobs, order := make(chan job), make(chan chan searched, workers*4)
	var running sync.WaitGroup
	defer running.Wait()
	defer stop()
	running.Go(func() {
		defer close(jobs)
		defer close(order)
		for _, one := range found {
			next := job{one, make(chan searched, 1)}
			select {
			case order <- next.done:
			case <-ctx.Done():
				return
			}
			select {
			case jobs <- next:
			case <-ctx.Done():
				return
			}
		}
	})
	for range workers {
		running.Go(func() {
			for next := range jobs {
				next.done <- q.look(next.entry)
			}
		})
	}

	passed, bytes := 0, 0
	for done := range order {
		var one searched
		select {
		case one = <-done:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		if one.skipped {
			r.Skipped++
		}
		for _, match := range one.matches {
			if passed < q.Offset {
				passed++
				continue
			}
			bytes += len(match.Path) + len(match.Text)
			for _, line := range slices.Concat(match.Before, match.After) {
				bytes += len(line)
			}
			if r.ends(len(r.Matches), bytes, q) {
				return
			}
			r.Matches = append(r.Matches, match)
		}
	}
	if ctx.Err() != nil {
		r.Truncated = "time"
	}
}

// look finds the lines of one file, no more of them than a page could need. what is not text holds none.
func (q Query) look(one entry) (result searched) {
	file, err := os.OpenFile(one.path, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return searched{skipped: true}
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, largestFile+1))
	if err != nil || len(data) > largestFile {
		return searched{skipped: true}
	}
	text := string(data)
	if strings.IndexByte(text, 0) >= 0 {
		return result
	}

	text = q.Redact(text)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text == "" {
		return result
	}
	around := func(from, to int) (cut []string) {
		for _, line := range lines[max(0, from):min(len(lines), to)] {
			cut = append(cut, shorten(line, 0))
		}
		return cut
	}
	for i, line := range lines {
		at := q.pattern.FindStringIndex(strings.TrimSuffix(line, "\r"))
		if at == nil {
			continue
		}
		result.matches = append(result.matches, Match{
			Path: strings.ToValidUTF8(one.shown, "�"), Line: i + 1, Text: shorten(line, at[0]),
			Before: around(i-q.Context, i), After: around(i+1, i+1+q.Context),
		})
		if len(result.matches) > q.Offset+q.Limit {
			break
		}
	}
	return result
}

// shorten keeps the part of a long line around a place in it.
func shorten(line string, at int) string {
	line = strings.TrimSuffix(line, "\r")
	if len(line) > longestLine {
		from := max(0, min(at-longestLine/4, len(line)-longestLine))
		to := from + longestLine
		for from > 0 && !utf8.RuneStart(line[from]) {
			from--
		}
		for to < len(line) && !utf8.RuneStart(line[to]) {
			to--
		}
		start, end := "", ""
		if from > 0 {
			start = "… "
		}
		if to < len(line) {
			end = " …"
		}
		line = start + line[from:to] + end
	}
	return strings.ToValidUTF8(line, "�")
}
