package ui

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/diff"
	"github.com/erdajt/wraith/internal/judge"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

const watchedMost = 16

type fileWrite struct {
	kept
	unified        string
	label          string
	added, removed int
}

// watchWrites keeps what the files an assistant's command names as its outputs hold before it runs: a
// redirection, tee or sed in place changes a file as surely as an edit does, and is shown and undone like one.
// a file that is not text or is too large to show is not watched, and no more than watchedMost of a command are.
func (a *App) watchWrites(record runner.Record) {
	var before []kept
	for _, path := range judge.Writes(record.Command) {
		if len(before) == watchedMost {
			break
		}
		if home, err := os.UserHomeDir(); err == nil && (path == "~" || strings.HasPrefix(path, "~/")) {
			path = filepath.Join(home, path[1:])
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(record.Directory, path)
		}
		path, err := filepath.Abs(path)
		if err != nil {
			continue
		}
		path = resolved(filepath.Clean(path))
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			before = append(before, kept{path: path, mode: 0o644})
		case err == nil && info.Mode().IsRegular():
			if text, err := fileText(path); err == nil && utf8.Valid(text) {
				before = append(before, kept{path: path, before: text, existed: true, mode: info.Mode().Perm()})
			}
		}
	}
	if len(before) > 0 {
		a.watched[record.ID] = before
	}
}

// settleWrites compares the files a finished command named with what they held before it. a command of a turn
// that is still going has its files kept for /undo with the turn's other changes.
func (a *App) settleWrites(record runner.Record) {
	before, watched := a.watched[record.ID]
	if !watched {
		return
	}
	delete(a.watched, record.ID)
	owner := a.conversationOf(record.Session)
	var wrote []fileWrite
	for _, k := range before {
		now, err := fileText(k.path)
		if err != nil || !utf8.Valid(now) || k.existed && string(now) == string(k.before) {
			continue
		}
		write := fileWrite{kept: k}
		write.after = sha256.Sum256(now)
		write.unified, write.added, write.removed = diff.Unified(string(k.before), string(now), 3)
		wrote = append(wrote, write)
		if owner != nil && record.Generation == owner.generation {
			owner.keepChange(write.kept)
		}
	}
	if len(wrote) > 0 {
		a.wrote[record.ID] = wrote
	}
}

// keepChange notes for /undo what a file held before the turn first changed it and what the turn last wrote.
// a file somebody else changed between two changes of the turn goes back to what they left in it, not past it.
func (c *conversation) keepChange(change kept) {
	if c.changedIn != c.generation {
		c.changedIn, c.changed = c.generation, nil
	}
	index := slices.IndexFunc(c.changed, func(k kept) bool { return k.path == change.path })
	switch {
	case index < 0:
		c.changed = append(c.changed, change)
	case change.existed && sha256.Sum256(change.before) == c.changed[index].after:
		c.changed[index].after = change.after
	default:
		c.changed[index] = change
	}
}

// writeRows are the rows for the files a command wrote: one each, with its diff, after the command's own row.
func (a *App) writeRows(id string) []session.Message {
	rows := make([]session.Message, 0, len(a.wrote[id]))
	for _, write := range a.wrote[id] {
		name, what := a.pathShown(write.path), "wrote "
		if write.label != "" {
			name = a.pathShown(write.label)
		}
		if !write.existed {
			what = "created "
		}
		counts := fmt.Sprintf("+%d −%d", write.added, write.removed)
		unified := a.Variables.Redact(write.unified)
		if len(unified) > diffKept {
			unified = unified[:strings.LastIndexByte(unified[:diffKept], '\n')+1] + "… the rest of the diff is not kept"
		}
		evidence := session.Evidence{Kind: "wrote", Title: a.Variables.Redact(what + name + " · " + counts), Output: a.Variables.Redact(name + ": " + counts + " lines"), Diff: unified, Target: write.path}
		rows = append(rows, evidence.Message())
	}
	return rows
}
