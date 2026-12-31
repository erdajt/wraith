package files

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// rule is one line of a .gitignore.
type rule struct {
	glob            Glob
	negated, folder bool
}

// scope is the rules of one file, for what lies in a folder, before those of the files further out.
type scope struct {
	outer *scope
	base  string
	rules []rule
}

// within adds the rules of a file to those that hold already.
func (s *scope) within(folder, file string) *scope {
	rules := parse(limited(file, 1<<20))
	if len(rules) == 0 {
		return s
	}
	return &scope{outer: s, base: strings.TrimSuffix(folder, "/") + "/", rules: rules}
}

// ignores tells whether git leaves out a path, given that it does not leave out the folder it is in. the last rule that
// speaks of it decides.
func (s *scope) ignores(path string, folder bool) bool {
	for ; s != nil; s = s.outer {
		inside := strings.TrimPrefix(path, s.base)
		for i := len(s.rules) - 1; i >= 0; i-- {
			if one := s.rules[i]; (folder || !one.folder) && one.glob.Match(inside) {
				return !one.negated
			}
		}
	}
	return false
}

// parse reads the rules of a .gitignore. a line git could not read either says nothing.
func parse(text string) []rule {
	var rules []rule
	for line := range strings.SplitSeq(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		end := 0
		for i := 0; i < len(line); i++ {
			if line[i] == ' ' {
				continue
			}
			if line[i] == '\\' {
				i++
			}
			end = min(i+1, len(line))
		}
		line = line[:end]
		if line == "" || line[0] == '#' {
			continue
		}

		one := rule{}
		line, one.negated = strings.CutPrefix(line, "!")
		line, one.folder = strings.CutSuffix(line, "/")
		name := !strings.Contains(line, "/")
		if line = strings.TrimPrefix(line, "/"); line == "" {
			continue
		}
		glob, err := compile(line, name, false)
		if err != nil {
			continue
		}
		one.glob = glob
		rules = append(rules, one)
	}
	return rules
}

// around collects the rules that hold in a folder before its own: the user's, the repository's and those of the
// folders above it. they do not hold where they would leave out the folder, as it was asked for.
func around(folder string) *scope {
	top, folders := folder, []string{}
	for at := folder; ; at = filepath.Dir(at) {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			top = at
			break
		}
		if at == filepath.Dir(at) {
			folders = nil
			break
		}
		folders = append(folders, at)
	}

	rules, at := repository(top), top
	for i := len(folders) - 1; i >= 0; i-- {
		rules = rules.within(at, filepath.Join(at, ".gitignore"))
		if at = folders[i]; rules.ignores(at, true) {
			return nil
		}
	}

	// build/* leaves out all that is in build, and * all that is anywhere but for what later rules take back.
	all := func(folder string) bool { return rules.ignores(filepath.Join(folder, "\x01"), false) }
	if folder != top && all(folder) && !all(filepath.Dir(folder)) {
		return nil
	}
	return rules
}

// repository is the rules that hold in a whole repository: those the user has for all of them and its own.
func repository(top string) *scope {
	var rules *scope
	return rules.within(top, excludes()).within(top, filepath.Join(gitFolder(top), "info", "exclude"))
}

// gitFolder is where a repository keeps what all its worktrees share.
func gitFolder(top string) string {
	folder := filepath.Join(top, ".git")
	link, ok := strings.CutPrefix(limited(folder, 4096), "gitdir:")
	if !ok {
		return folder
	}
	folder = joined(top, strings.TrimSpace(link))
	if common := strings.TrimSpace(limited(filepath.Join(folder, "commondir"), 4096)); common != "" {
		return joined(folder, common)
	}
	return folder
}

// excludes is the file with the rules the user has for every repository.
func excludes() string {
	home, _ := os.UserHomeDir()
	settings := os.Getenv("XDG_CONFIG_HOME")
	if settings == "" {
		settings = filepath.Join(home, ".config")
	}
	file := filepath.Join(settings, "git", "ignore")
	for _, config := range []string{filepath.Join(settings, "git", "config"), filepath.Join(home, ".gitconfig")} {
		section := ""
		for line := range strings.SplitSeq(limited(config, 1<<20), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				section = strings.ToLower(line)
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok || section != "[core]" || !strings.EqualFold(strings.TrimSpace(key), "excludesfile") {
				continue
			}
			file = strings.Trim(strings.TrimSpace(value), `"`)
			if below, ok := strings.CutPrefix(file, "~/"); ok {
				file = filepath.Join(home, below)
			}
		}
	}
	return file
}

func joined(folder, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(folder, path)
}

// limited is the start of a regular file, or nothing.
func limited(path string, most int64) string {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	data, _ := io.ReadAll(io.LimitReader(file, most))
	return string(data)
}
