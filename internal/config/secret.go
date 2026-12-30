package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// secrets are the names of what may hold one in the configuration folder.
var secrets = []string{"config.yaml", "config.yaml.v*", "config.json", "variables/"}

const longestPath = 4096

// Secret tells whether a path leads to what wraith keeps from an assistant: "in" for such a file and for all below such
// a folder, "above" for a folder with one somewhere below it. links are followed. a pattern has the wildcards of a
// shell, and a part of it with a $ may be anything; a link that only a wildcard finds is not followed.
func Secret(path, directory, data string, pattern bool) string {
	if len(path) > longestPath {
		return ""
	}
	directory = Resolved(directory)
	kept := []string{filepath.Join(Resolved(data), "chatgpt"), Resolved(filepath.Join(data, "chatgpt"))}
	for _, name := range secrets {
		kept = append(kept, filepath.Join(directory, name))
	}
	entries, _ := os.ReadDir(directory)
	for _, entry := range entries {
		if matched(entry.Name()) {
			place := filepath.Join(directory, entry.Name())
			kept = append(kept, place, Resolved(place))
		}
	}
	for _, folder := range []string{filepath.Join(directory, "variables"), filepath.Join(data, "chatgpt")} {
		files, _ := os.ReadDir(folder)
		for _, file := range files {
			if file.Type()&os.ModeSymlink != 0 {
				kept = append(kept, Resolved(filepath.Join(folder, file.Name())))
			}
		}
	}

	found := ""
	for _, path := range []string{Resolved(path), filepath.Join(Resolved(filepath.Dir(path)), filepath.Base(path))} {
		for _, place := range kept {
			switch leads(path, place, pattern) {
			case "in":
				return "in"
			case "above":
				found = "above"
			}
		}
	}
	return found
}

func matched(name string) bool {
	return slices.ContainsFunc(secrets, func(secret string) bool {
		ok, _ := filepath.Match(strings.TrimSuffix(secret, "/"), name)
		return ok
	})
}

// Resolved follows the links in as much of a path as exists, so a file is judged by where it really is.
func Resolved(path string) string {
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	for at := path; ; at = filepath.Dir(at) {
		if real, err := filepath.EvalSymlinks(at); err == nil {
			return filepath.Join(real, strings.TrimPrefix(path, at))
		} else if at == filepath.Dir(at) {
			return path
		}
	}
}

func leads(path, place string, pattern bool) string {
	parts := func(path string) []string {
		return strings.FieldsFunc(path, func(r rune) bool { return r == filepath.Separator })
	}
	names, wanted := parts(path), parts(place)
	for i, want := range wanted {
		if i == len(names) {
			return "above"
		}
		if pattern && names[i] == "**" {
			return below(names[i+1:], wanted[i:])
		}
		if names[i] != want && !(pattern && couldBe(names[i], want)) {
			return ""
		}
	}
	return "in"
}

// below tells what a pattern reaches from a ** on. that goes through no hidden folder unless one is named after it.
func below(names, wanted []string) string {
	hidden := func(name string) bool { return name[0] == '.' }
	if slices.ContainsFunc(wanted, hidden) && !slices.ContainsFunc(names, hidden) {
		return ""
	}
	return "in"
}

// couldBe tells whether a shell may put a name in place of a word. a wildcard does not stand for a leading dot.
func couldBe(word, name string) bool {
	if strings.Contains(word, "$") {
		return true
	}
	if name[0] == '.' && strings.ContainsAny(word[:1], "*?[") {
		return false
	}
	ok, err := filepath.Match(strings.ReplaceAll(word, "[!", "[^"), name)
	return ok || err != nil
}
