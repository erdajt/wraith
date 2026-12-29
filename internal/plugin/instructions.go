package plugin

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
)

// Instruction is a text a package adds to what the assistant is told in every conversation.
type Instruction struct {
	ID, Text, Owner string
	Order           int
}

const (
	maxInstructions     = 32
	maxInstruction      = 16 << 10
	maxInstructionBytes = 64 << 10
)

// installInstructions keeps the texts by order, then package, then id.
func (e *engine) installInstructions(api *lua.LTable) {
	api.RawSetString("instructions", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"add": func(L *lua.LState) int {
			added := Instruction{ID: L.CheckString(1), Text: strings.TrimSpace(L.CheckString(2)), Owner: e.owner, Order: 100}
			if options := L.OptTable(3, nil); options != nil {
				var decoded struct {
					Order *int `json:"order"`
				}
				decodeTypedValue(L, options, &decoded)
				if decoded.Order != nil {
					added.Order = *decoded.Order
				}
			}
			if !gateName.MatchString(added.ID) {
				L.RaiseError("invalid id of instructions: %s", added.ID)
			}
			if added.Text == "" || len(added.Text) > maxInstruction || !utf8.ValidString(added.Text) || strings.ContainsRune(added.Text, 0) {
				L.RaiseError("instructions need 1 byte to 16 kib of text")
			}
			if added.Order < 0 || added.Order > 1000 {
				L.RaiseError("the order of instructions is 0 to 1000")
			}
			if slices.Contains(e.manifest.Instructions, added) {
				return 0
			}

			e.registration(L)
			all := append(e.withoutInstruction(added.ID), added)
			size := 0
			for _, i := range all {
				size += len(i.Text)
			}
			if len(all) > maxInstructions || size > maxInstructionBytes {
				L.RaiseError("the instructions of all packages exceed %d texts or 64 kib", maxInstructions)
			}
			slices.SortFunc(all, func(a, b Instruction) int {
				return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(PackageOf(a.Owner), PackageOf(b.Owner)), cmp.Compare(a.ID, b.ID))
			})
			e.manifest.Instructions = all
			return 0
		},
		"remove": func(L *lua.LState) int {
			if left := e.withoutInstruction(L.CheckString(1)); len(left) < len(e.manifest.Instructions) {
				e.registration(L)
				e.manifest.Instructions = left
			}
			return 0
		},
	}))
}

// withoutInstruction copies every text but the one the current package added under an id.
func (e *engine) withoutInstruction(id string) []Instruction {
	return slices.DeleteFunc(slices.Clone(e.manifest.Instructions), func(i Instruction) bool { return i.ID == id && i.Owner == e.owner })
}
