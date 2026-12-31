package plugin

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/files"
	"github.com/erdajt/wraith/internal/variables"
	lua "github.com/yuin/gopher-lua"
)

// searchTime ends a search in time for a tool to answer with what was found.
const searchTime = 20 * time.Second

// searchFiles starts to look for files, or for lines in them, below a path. nothing a private value or a secret place
// is made of can be found: not what they hold, and not that they hold it.
func (e *engine) searchFiles(L *lua.LState) int {
	path := L.CheckString(1)
	if path == "" || len(path) > 4096 || strings.ContainsRune(path, 0) {
		L.RaiseError("fs.search: path is empty, too long or contains nul")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		L.RaiseError("fs.search: %v", err)
	}
	options := struct {
		Files      string `json:"files"`
		Pattern    string `json:"pattern"`
		IgnoreCase bool   `json:"ignore_case"`
		Context    int    `json:"context"`
		Sort       string `json:"sort"`
		Offset     int    `json:"offset"`
		Limit      int    `json:"limit"`
		Ignored    bool   `json:"ignored"`
	}{Sort: "path", Limit: 1000}
	callback := L.CheckFunction(L.GetTop())
	if table, ok := L.Get(2).(*lua.LTable); ok {
		decodeTypedValue(L, table, &options)
	}
	switch {
	case options.Context < 0 || options.Context > 10:
		L.RaiseError("fs.search: context must be between 0 and 10")
	case options.Limit < 1 || options.Limit > 1000:
		L.RaiseError("fs.search: limit must be between 1 and 1000")
	case options.Offset < 0 || options.Offset > 1<<31:
		L.RaiseError("fs.search: offset must be between 0 and 2147483648")
	case options.Sort != "path" && options.Sort != "modified":
		L.RaiseError("fs.search: sort is path or modified")
	}

	query := files.Query{
		Path: path, Files: options.Files, Pattern: options.Pattern, IgnoreCase: options.IgnoreCase, Context: options.Context,
		Newest: options.Sort == "modified", Offset: options.Offset, Limit: options.Limit, Ignored: options.Ignored,
		Secret: func(path string) string { return e.secret(path, false) },
		Redact: variables.Unknown(e.hidden).Redact,
	}
	if err := query.Prepare(); err != nil {
		L.RaiseError("fs.search: %v", err)
	}
	id := e.reserveResource(L, "fs.search", callback, func(ctx context.Context, _ *resourceSink) resourceResult {
		ctx, cancel := context.WithTimeout(ctx, searchTime)
		defer cancel()
		found, err := files.Search(ctx, query)
		if err != nil {
			return resourceResult{Err: fmt.Errorf("fs.search %q: %w", path, err)}
		}
		return resourceResult{Data: searchResult(query, found)}
	})
	L.Push(lua.LString(id))
	return 1
}

// searchResult is what a search found as lua gets it.
func searchResult(query files.Query, found files.Result) map[string]any {
	result := map[string]any{"path": query.Path, "skipped": found.Skipped}
	if found.Truncated != "" {
		result["truncated"] = found.Truncated
	}
	if found.Next > 0 {
		result["next_offset"] = found.Next
	}
	if query.Pattern == "" {
		result["files"] = found.Files
		return result
	}

	matches := make([]any, len(found.Matches))
	for i, match := range found.Matches {
		matches[i] = map[string]any{
			"path": match.Path, "line": match.Line, "text": match.Text, "before": match.Before, "after": match.After,
		}
	}
	result["matches"] = matches
	return result
}
