package judge

import (
	"path/filepath"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Writes lists the files a shell command names as the places it writes to: what its output is redirected into,
// what tee is given and what sed changes in place. a path the shell computes is not listed, and after the
// command changes directory only a path from the root is, because the others no longer say where they are.
// the list is what the command says, not what it does: a caller compares the files before and after.
func Writes(command string) []string {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		return nil
	}
	var paths []string
	moved := false
	add := func(path string) {
		if path == "" || path == "-" || strings.HasPrefix(path, "/dev/") || strings.HasPrefix(path, "/proc/") || slices.Contains(paths, path) {
			return
		}
		paths = append(paths, path)
	}
	syntax.Walk(file, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.Redirect:
			switch node.Op {
			case syntax.RdrOut, syntax.AppOut, syntax.RdrAll, syntax.AppAll, syntax.ClbOut:
				if target, ok := literal(node.Word, false); ok {
					add(target)
				}
			}
		case *syntax.CallExpr:
			var words []string
			for _, word := range node.Args {
				text, ok := literal(word, false)
				if !ok {
					break
				}
				words = append(words, text)
			}
			if len(words) == 0 {
				return true
			}
			switch filepath.Base(words[0]) {
			case "cd", "pushd", "popd":
				moved = true
			case "tee":
				for _, word := range words[1:] {
					if !strings.HasPrefix(word, "-") {
						add(word)
					}
				}
			case "sed":
				// in place is --in-place, or an i among the short options: -i, -i.bak, -ni.
				if !slices.ContainsFunc(words[1:], func(word string) bool {
					short := strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--")
					return strings.HasPrefix(word, "--in-place") || short && strings.Contains(word, "i")
				}) {
					return true
				}
				for _, word := range words[1:] {
					if !strings.HasPrefix(word, "-") {
						add(word)
					}
				}
			}
		}
		return true
	})
	if moved {
		paths = slices.DeleteFunc(paths, func(path string) bool { return !filepath.IsAbs(path) })
	}
	return paths
}
