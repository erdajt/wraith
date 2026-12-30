package plugin

import (
	"os"

	"github.com/erdajt/wraith/internal/outputs"
	"github.com/erdajt/wraith/internal/shell"
	lua "github.com/yuin/gopher-lua"
)

// installShell lets a package read what a piece of shell source would run and write text as a word of it.
func (e *engine) installShell(api *lua.LTable) {
	L := e.L
	table := L.NewTable()
	for name, read := range map[string]func(string) (shell.Source, error){"parse": shell.Parse, "outline": shell.Outline} {
		table.RawSetString(name, L.NewFunction(func(L *lua.LState) int {
			source, err := read(L.CheckString(1))
			if err != nil {
				L.Push(lua.LNil)
				L.Push(lua.LString(err.Error()))
				return 2
			}
			L.Push(shellSource(L, source))
			return 1
		}))
	}
	table.RawSetString("quote", L.NewFunction(func(L *lua.LState) int {
		word, err := shell.Quote(L.CheckString(1))
		if err != nil {
			L.Push(lua.LNil)
			L.Push(lua.LString(err.Error()))
			return 2
		}
		L.Push(lua.LString(word))
		return 1
	}))
	table.RawSetString("writes", L.NewFunction(func(L *lua.LState) int {
		paths := L.NewTable()
		for _, path := range outputs.Writes(L.CheckString(1), os.Getenv("HOME")) {
			paths.Append(lua.LString(path))
		}
		L.Push(paths)
		return 1
	}))
	api.RawSetString("shell", table)
}

// shellSource is source as a table. text and pattern are missing where the shell decides what the word is.
func shellSource(L *lua.LState, source shell.Source) *lua.LTable {
	word := func(w shell.Word) *lua.LTable {
		table := L.NewTable()
		table.RawSetString("first", lua.LNumber(w.First))
		table.RawSetString("last", lua.LNumber(w.Last))
		if w.Text != nil {
			table.RawSetString("text", lua.LString(*w.Text))
		}
		if w.Pattern != nil {
			table.RawSetString("pattern", lua.LString(*w.Pattern))
		}
		return table
	}

	commands := L.CreateTable(len(source.Commands), 0)
	for _, c := range source.Commands {
		words, assignments, redirects := L.NewTable(), L.NewTable(), L.NewTable()
		for _, w := range c.Words {
			words.Append(word(w))
		}
		for _, a := range c.Assignments {
			entry := L.NewTable()
			entry.RawSetString("name", lua.LString(a.Name))
			if a.Value != nil {
				entry.RawSetString("value", word(*a.Value))
			}
			assignments.Append(entry)
		}
		for _, r := range c.Redirects {
			entry := L.NewTable()
			entry.RawSetString("op", lua.LString(r.Op))
			entry.RawSetString("target", word(r.Target))
			redirects.Append(entry)
		}
		command := L.NewTable()
		command.RawSetString("inner", lua.LBool(c.Inner))
		command.RawSetString("words", words)
		command.RawSetString("assignments", assignments)
		command.RawSetString("redirects", redirects)
		commands.Append(command)
	}
	result := L.NewTable()
	result.RawSetString("simple", lua.LBool(source.Simple))
	result.RawSetString("commands", commands)
	return result
}
