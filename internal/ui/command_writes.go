package ui

import (
	"fmt"

	"github.com/erdajt/wraith/internal/session"
)

const watchedMost = 16

type fileWrite struct {
	path           string
	existed        bool
	unified        string
	label          string
	added, removed int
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
		if kept, cut := shortDiff(unified); cut {
			unified = kept + diffCut
		}
		evidence := session.Evidence{Kind: "wrote", Title: a.Variables.Redact(what + name + " · " + counts), Output: a.Variables.Redact(name + ": " + counts + " lines"), Diff: unified, Target: write.path}
		rows = append(rows, evidence.Message())
	}
	return rows
}
