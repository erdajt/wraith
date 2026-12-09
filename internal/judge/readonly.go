package judge

import (
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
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
	"rg":   {"--pre"},
	"file": {"-C", "--compile"},
	"tree": {"-o", "--output"},
	"git":  {"--output", "--ext-diff", "--textconv"},
}

// gitReads are the git subcommands that only read the repository.
var gitReads = []string{"status", "log", "diff", "show", "rev-parse", "ls-files", "blame"}

// ReadOnly reports whether a shell command plainly does nothing but read and print: every program in it is a known
// reader, nothing is written to a file, and no part of it is computed by running something else. The check's own
// rules call reading safe anywhere, so such a command needs no model call to be cleared. Anything this cannot see
// through is not read-only: it goes to the check like every other request.
func ReadOnly(command string) bool {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) == 0 {
		return false
	}
	for _, statement := range file.Stmts {
		if !reads(statement) {
			return false
		}
	}
	return true
}

// reads reports whether one statement only reads.
func reads(statement *syntax.Stmt) bool {
	if statement == nil || statement.Cmd == nil || statement.Coprocess || statement.Background {
		return false
	}
	for _, redirect := range statement.Redirs {
		if !harmless(redirect) {
			return false
		}
	}
	switch command := statement.Cmd.(type) {
	case *syntax.BinaryCmd:
		return reads(command.X) && reads(command.Y)
	case *syntax.CallExpr:
		if len(command.Assigns) > 0 || len(command.Args) == 0 {
			return false
		}
		words := make([]string, len(command.Args))
		for index, word := range command.Args {
			text, ok := literal(word, index > 0)
			if !ok {
				return false
			}
			words[index] = text
		}
		return reader(words)
	}
	return false
}

// reader reports whether a program and its arguments are one of the known readers used as a reader.
func reader(words []string) bool {
	name := words[0]
	if !slices.Contains(readers, name) {
		return false
	}
	for _, argument := range words[1:] {
		for _, flag := range writes[name] {
			if argument == flag || strings.HasPrefix(argument, flag+"=") {
				return false
			}
		}
	}
	if name == "git" {
		// the subcommand comes first, so no option of git itself can change what runs.
		return len(words) > 1 && slices.Contains(gitReads, words[1])
	}
	return true
}

// harmless reports whether a redirection writes nowhere: it discards output, joins two streams or reads a file.
func harmless(redirect *syntax.Redirect) bool {
	if redirect.Hdoc != nil || redirect.Word == nil {
		return false
	}
	target, ok := literal(redirect.Word, false)
	if !ok {
		return false
	}
	switch redirect.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrAll, syntax.AppAll:
		return target == "/dev/null"
	case syntax.DplOut:
		return target == "1" || target == "2"
	case syntax.RdrIn:
		return true
	}
	return false
}

// literal returns a word's text when the shell computes none of it by running something. A variable may stand
// in an argument, never in the name of the program.
func literal(word *syntax.Word, variables bool) (string, bool) {
	var text strings.Builder
	var walk func(parts []syntax.WordPart) bool
	walk = func(parts []syntax.WordPart) bool {
		for _, part := range parts {
			switch part := part.(type) {
			case *syntax.Lit:
				text.WriteString(part.Value)
			case *syntax.SglQuoted:
				if part.Dollar {
					return false
				}
				text.WriteString(part.Value)
			case *syntax.DblQuoted:
				if part.Dollar || !walk(part.Parts) {
					return false
				}
			case *syntax.ParamExp:
				// a plain $NAME or ${NAME}: no default, no substitution, no indirection.
				if !variables || part.Param == nil || part.Excl || part.Length || part.Width || part.Index != nil ||
					part.Slice != nil || part.Repl != nil || part.Exp != nil || part.Names != 0 {
					return false
				}
				text.WriteString("$" + part.Param.Value)
			default:
				return false
			}
		}
		return true
	}
	if !walk(word.Parts) {
		return "", false
	}
	return text.String(), true
}
