package judge

import (
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/shell"
)

// readers are commands that only read and print, whatever their arguments, apart from the flags named in writes.
var readers = []string{
	"ls", "cat", "head", "tail", "wc", "stat", "file", "pwd", "whoami", "id", "uname", "echo", "printf", "test", "[",
	"true", "false", "which", "basename", "dirname", "realpath", "readlink", "du", "df", "grep", "egrep", "fgrep", "rg",
	"cut", "tr", "nl", "tac", "md5sum", "sha1sum", "sha256sum", "sha512sum", "diff", "cmp", "tree", "free", "uptime",
	"nproc", "arch", "groups", "ps", "git",
}

// writes are the flags that make one of the readers write a file or run another program.
var writes = map[string][]string{
	"rg":     {"--pre", "--hostname-bin"},
	"file":   {"-C", "--compile"},
	"tree":   {"-o", "-R", "--output"},
	"git":    {"--output", "--ext-diff", "--textconv"},
	"printf": {"-v"},
	"test":   {"-v"},
	"[":      {"-v"},
}

// gitReads are the git subcommands that only read the repository.
var gitReads = []string{"status", "log", "diff", "show", "rev-parse", "ls-files", "blame"}

// ReadOnly reports whether a shell command plainly does nothing but read and print: every program in it is a known
// reader, nothing is written to a file, and no part of it is computed by running something else. the check's rules
// call reading safe anywhere, so it needs no model call; anything this cannot see through goes to the check.
func ReadOnly(command string) bool {
	source, err := shell.Parse(command)
	if err != nil || !source.Simple || len(source.Commands) == 0 {
		return false
	}
	return !slices.ContainsFunc(source.Commands, func(c shell.Command) bool { return !reads(c) })
}

// reads reports whether one command only reads. a variable or a wildcard may stand in an argument, never in the name of
// the program. git's subcommand comes first, so no option of git itself can change what runs.
func reads(command shell.Command) bool {
	if len(command.Assignments) > 0 || len(command.Words) == 0 || command.Words[0].Text == nil || slices.ContainsFunc(command.Redirects, writing) {
		return false
	}
	name := *command.Words[0].Text
	if !slices.Contains(readers, name) {
		return false
	}
	for _, word := range command.Words[1:] {
		if word.Pattern == nil || indexes(*word.Pattern) {
			return false
		}
		if slices.ContainsFunc(writes[name], func(flag string) bool { return sets(*word.Pattern, flag) }) {
			return false
		}
	}
	return name != "git" || len(command.Words) > 1 && slices.Contains(gitReads, *command.Words[1].Pattern)
}

// indexes reports whether a word may hold an index with a command in it: test, printf and zsh run one there even when it
// is quoted.
func indexes(word string) bool {
	_, index, _ := strings.Cut(word, "[")
	return strings.Contains(index, "$(") || strings.Contains(index, "`")
}

// sets reports whether a word may be a flag: a long one cut short or with a value, a short one among others.
func sets(word, flag string) bool {
	if strings.HasPrefix(flag, "--") {
		name, _, _ := strings.Cut(word, "=")
		return len(name) > 2 && strings.HasPrefix(flag, name)
	}
	return strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") && strings.Contains(word, flag[1:])
}

// writing reports whether a redirection may write somewhere: it does anything but discard output, join two streams or
// read a file.
func writing(redirect shell.Redirect) bool {
	if redirect.Target.Text == nil {
		return true
	}
	switch target := *redirect.Target.Text; redirect.Op {
	case ">", ">>", "&>", "&>>":
		return target != "/dev/null"
	case ">&":
		return target != "1" && target != "2"
	case "<":
		return false
	}
	return true
}
