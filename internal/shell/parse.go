// Package shell reads and writes shell source without knowing what any command does.
package shell

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// MaxSource is the longest source that is read, which is also the longest command linux hands to a shell.
const MaxSource = 128<<10 - 1

const (
	maxWords   = 4096
	maxOutline = 4 * maxWords
)

// Source is what a piece of shell source runs, in the order it is written. it is simple when it holds nothing but
// commands joined by ; a new line, &&, || and pipes.
type Source struct {
	Simple   bool
	Commands []Command
}

// Command is one statement with words, assignments or redirects of its own. it is inner when it runs to make a word of
// another one: a quote in it can mean something else than where it stands.
type Command struct {
	Inner       bool
	Assignments []Assignment
	Words       []Word
	Redirects   []Redirect
}

// Assignment has no value when it is an array or sets an element of one.
type Assignment struct {
	Name  string
	Value *Word
}

type Redirect struct {
	Op     string
	Target Word
}

// Word is one word as written from the byte First to the byte Last, both counted from one. text is there when the shell
// makes exactly this one word of it. pattern still has $NAME, wildcards and a leading ~ in it, and is there when nothing
// is run to get the word.
type Word struct {
	First, Last   int
	Text, Pattern *string
}

type reader struct {
	source string
	out    Source
	words  int
	doubt  error
}

// Parse reads source as bash does, and says why when it cannot tell what would run.
func Parse(source string) (Source, error) {
	switch {
	case strings.ContainsAny(source, "\x00\r"):
		return Source{}, errors.New("the source has a null byte or a carriage return")
	case strings.Contains(source, "$\\\n"):
		return Source{}, errors.New("a line is continued after a dollar sign")
	}
	out, doubt, err := read(source)
	if err = cmp.Or(err, doubt); err != nil {
		return Source{}, err
	}
	return out, nil
}

// Outline reads source like Parse and does not say where a shell may read it in another way. it serves to look at what
// a command names, never to decide on it or to change it. source with more in it than a package has time to look at is
// refused.
func Outline(source string) (Source, error) {
	out, _, err := read(source)
	return out, err
}

// read lists what source holds, with a reason to doubt it when there is one.
func read(source string) (Source, error, error) {
	if len(source) > MaxSource {
		return Source{}, nil, errors.New("the source reaches 128 kib")
	}

	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(source), "")
	if err != nil {
		return Source{}, nil, err
	}

	r := reader{source: source, out: Source{Simple: true}}
	for _, statement := range file.Stmts {
		r.out.Simple = r.out.Simple && simple(statement)
	}
	inner := map[*syntax.Stmt]bool{}
	syntax.Walk(file, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.Word:
			markInner(node, inner)
		case *syntax.Stmt:
			r.statement(node, inner[node])
		case *syntax.CoprocClause:
			r.doubt = errors.New("the name of a coprocess can be its program")
		}
		return true
	})
	if r.words+len(r.out.Commands) > maxOutline {
		return Source{}, nil, fmt.Errorf("the source has more than %d words and commands", maxOutline)
	}
	return r.out, r.doubt, nil
}

// markInner notes the statements that run to make a word.
func markInner(word *syntax.Word, inner map[*syntax.Stmt]bool) {
	syntax.Walk(word, func(node syntax.Node) bool {
		statement, ok := node.(*syntax.Stmt)
		if !ok {
			return true
		}
		if inner[statement] {
			return false
		}
		inner[statement] = true
		return true
	})
}

// simple reports whether a statement is a command or a chain of them, none left running behind.
func simple(statement *syntax.Stmt) bool {
	if statement.Background || statement.Coprocess || statement.Disown {
		return false
	}
	switch command := statement.Cmd.(type) {
	case nil, *syntax.CallExpr, *syntax.DeclClause:
		return true
	case *syntax.BinaryCmd:
		return simple(command.X) && simple(command.Y)
	}
	return false
}

// statement lists what a statement has of its own. export and the like are commands whose operands are assignments.
func (r *reader) statement(statement *syntax.Stmt, inner bool) {
	command := Command{Inner: inner}
	switch cmd := statement.Cmd.(type) {
	case *syntax.CallExpr:
		for _, assign := range cmd.Assigns {
			r.assign(&command, assign)
		}
		for _, word := range cmd.Args {
			command.Words = append(command.Words, r.word(word))
		}
	case *syntax.DeclClause:
		for _, assign := range cmd.Assigns {
			r.assign(&command, assign)
		}
		command.Words = append(command.Words, r.name(cmd.Variant))
		for _, assign := range cmd.Args {
			r.assign(&command, assign)
		}
	}
	for _, redirect := range statement.Redirs {
		if redirect.Word == nil {
			continue
		}
		target := Redirect{Op: redirect.Op.String(), Target: r.word(redirect.Word)}
		if strings.HasSuffix(target.Op, "&") && target.Target.Last > target.Target.First && r.source[target.Target.First-1] == '-' {
			r.doubt = errors.New("a word follows a closed output without a space")
		}
		command.Redirects = append(command.Redirects, target)
	}
	if len(command.Words)+len(command.Assignments)+len(command.Redirects) > 0 {
		r.out.Commands = append(r.out.Commands, command)
	}
}

// assign adds an assignment, or the plain word that export and the like take in its place. the parser misplaces a value
// when a line is continued inside the name before it.
func (r *reader) assign(command *Command, assign *syntax.Assign) {
	switch {
	case assign.Name == nil:
		command.Words = append(command.Words, r.word(assign.Value))
	case assign.Naked && assign.Index == nil:
		command.Words = append(command.Words, r.name(assign.Name))
	case assign.Value == nil || assign.Index != nil:
		command.Assignments = append(command.Assignments, Assignment{Name: assign.Name.Value})
	default:
		value := r.word(assign.Value)
		if value.First < 2 || r.source[value.First-2] != '=' {
			r.doubt = errors.New("a line is continued inside the name of an assignment")
		}
		command.Assignments = append(command.Assignments, Assignment{Name: assign.Name.Value, Value: &value})
	}
}

// name is a word the shell takes as it stands.
func (r *reader) name(lit *syntax.Lit) Word {
	r.count()
	return Word{First: int(lit.Pos().Offset()) + 1, Last: int(lit.End().Offset()), Text: &lit.Value, Pattern: &lit.Value}
}

func (r *reader) word(word *syntax.Word) Word {
	r.count()
	out := Word{First: int(word.Pos().Offset()) + 1, Last: int(word.End().Offset())}
	d := decoder{exact: true}
	if d.parts(word.Parts, false) {
		text := d.text.String()
		out.Pattern = &text
		if d.exact {
			out.Text = &text
		}
	}
	return out
}

func (r *reader) count() {
	if r.words++; r.words > maxWords {
		r.doubt = fmt.Errorf("the source has more than %d words", maxWords)
	}
}
