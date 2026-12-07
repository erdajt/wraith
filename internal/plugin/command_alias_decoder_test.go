package plugin

import (
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestCommandAliasDecoderAcceptsExplicitNames preserves declaration order and independent decoded storage.
func TestCommandAliasDecoderAcceptsExplicitNames(t *testing.T) {
	L := lua.NewState()
	t.Cleanup(L.Close)

	for _, names := range [][]string{
		{}, {"Probe", "probe", "Probe.inspect", "Probe!"},
		{"A", "B", "C", "D", "E", "F", "G", strings.Repeat("X", 80)},
	} {
		table := L.NewTable()
		for _, name := range names {
			table.Append(lua.LString(name))
		}

		aliases, err := decodeCommandAliases(table)
		if err != nil || len(aliases) != len(names) {
			t.Fatalf("valid alias array rejected: %v", err)
		}
		for i, name := range names {
			if aliases[i] != name {
				t.Fatal("decoder changed alias order or case")
			}
		}
		if len(names) > 0 {
			table.RawSetInt(1, lua.LString("Changed"))
			if aliases[0] != names[0] {
				t.Fatal("decoded aliases share storage with the source table")
			}
		}
	}
}

// TestCommandAliasDecoderRejectsMalformedArrays refuses coercion, sparse arrays and unsupported identifiers.
func TestCommandAliasDecoderRejectsMalformedArrays(t *testing.T) {
	L := lua.NewState()
	t.Cleanup(L.Close)

	for _, test := range []struct {
		name  string
		value func() lua.LValue
	}{
		{"nil", func() lua.LValue { return lua.LNil }},
		{"boolean", func() lua.LValue { return lua.LFalse }},
		{"string", func() lua.LValue { return lua.LString("Probe") }},
		{"number", func() lua.LValue { return lua.LNumber(1) }},
		{"sparse", func() lua.LValue {
			v := L.NewTable()
			v.RawSetInt(2, lua.LString("Probe"))
			return v
		}},
		{"zero index", func() lua.LValue {
			v := L.NewTable()
			v.RawSetInt(0, lua.LString("Probe"))
			return v
		}},
		{"negative index", func() lua.LValue {
			v := L.NewTable()
			v.RawSetInt(-1, lua.LString("Probe"))
			return v
		}},
		{"fractional index", func() lua.LValue {
			v := L.NewTable()
			v.RawSet(lua.LNumber(1.5), lua.LString("Probe"))
			return v
		}},
		{"mixed keys", func() lua.LValue {
			v := L.NewTable()
			v.Append(lua.LString("Probe"))
			v.RawSetString("other", lua.LString("Other"))
			return v
		}},
		{"string index", func() lua.LValue {
			v := L.NewTable()
			v.RawSetString("1", lua.LString("Probe"))
			return v
		}},
		{"metatable", func() lua.LValue {
			v := L.NewTable()
			v.Append(lua.LString("Probe"))
			L.SetMetatable(v, L.NewTable())
			return v
		}},
		{"numeric value", func() lua.LValue {
			v := L.NewTable()
			v.Append(lua.LNumber(1))
			return v
		}},
		{"table value", func() lua.LValue {
			v := L.NewTable()
			v.Append(L.NewTable())
			return v
		}},
		{"duplicate", func() lua.LValue {
			v := L.NewTable()
			v.Append(lua.LString("Probe"))
			v.Append(lua.LString("Probe"))
			return v
		}},
		{"ninth alias", func() lua.LValue {
			v := L.NewTable()
			for _, name := range []string{"A", "B", "C", "D", "E", "F", "G", "H", "I"} {
				v.Append(lua.LString(name))
			}
			return v
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if aliases, err := decodeCommandAliases(test.value()); err == nil || len(aliases) != 0 {
				t.Fatalf("malformed array accepted or returned partial aliases: %v %v", aliases, err)
			}
		})
	}

	for _, name := range []string{"", strings.Repeat("X", 81), "bad name", "/Probe", ":Probe", "Probe..child", "Probe.", ".Probe", "Probe!!", "雪", "Probe\x00", "Probe\xff", "Probe?"} {
		table := L.NewTable()
		table.Append(lua.LString("Valid"))
		table.Append(lua.LString(name))
		if aliases, err := decodeCommandAliases(table); err == nil || len(aliases) != 0 {
			t.Fatalf("invalid identifier accepted or leaked partial output: %q", name)
		}
		if table.RawGetInt(2) != lua.LString(name) {
			t.Fatal("validation mutated the source table")
		}
	}
}
