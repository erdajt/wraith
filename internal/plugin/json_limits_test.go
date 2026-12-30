package plugin

import (
	"strings"
	"testing"
)

// TestJSONEncodeLimitsRejectInvalidOptions keeps optional budgets strict and local to each call.
func TestJSONEncodeLimitsRejectInvalidOptions(t *testing.T) {
	for name, options := range map[string]string{
		"false": "false", "string": "'limit'", "number": "1", "function": "function() end",
		"unknown": "{depth=1}", "indent": "{indent=9}", "array": "{1}", "mixed": "{max_nodes=1,extra=1}",
		"zero": "{max_depth=0}", "negative": "{max_nodes=-1}", "fraction": "{max_bytes=1.5}",
		"nan": "{max_nodes=0/0}", "infinity": "{max_bytes=1/0}", "coercion": "{max_depth='2'}",
		"boolean": "{max_nodes=true}", "table": "{max_bytes={}}", "depth cap": "{max_depth=33}",
		"node cap": "{max_nodes=131073}", "byte cap": "{max_bytes=8388609}",
	} {
		t.Run(name, func(t *testing.T) {
			L := jsonFixture(t)
			if err := L.DoString(`wraith.json.encode(0,` + options + `)`); err == nil {
				t.Fatal("invalid encode limits accepted")
			}
			if err := L.DoString(`assert(wraith.json.encode({true}) == "[true]")`); err != nil {
				t.Fatal("rejected options changed defaults:", err)
			}
		})
	}
	for _, call := range []string{`wraith.json.encode()`, `wraith.json.encode(true,{},nil)`} {
		L := jsonFixture(t)
		if err := L.DoString(call); err == nil {
			t.Fatalf("invalid arity accepted: %s", call)
		}
	}
}

// TestJSONEncodeLimitsCountValuesAndKeys distinguishes object keys from implicit array indexes.
func TestJSONEncodeLimitsCountValuesAndKeys(t *testing.T) {
	for _, test := range []struct {
		name, value, limits, want string
		valid                     bool
	}{
		{"scalar", "0", "{max_depth=1,max_nodes=1,max_bytes=1}", "0", true},
		{"empty array", "wraith.json.array()", "{max_nodes=1}", "[]", true},
		{"empty object", "wraith.json.object()", "{max_nodes=1}", "{}", true},
		{"array boundary", "{false,wraith.json.null,true}", "{max_nodes=4}", "[false,null,true]", true},
		{"array overflow", "{false,wraith.json.null,true}", "{max_nodes=3}", "", false},
		{"object boundary", "{a={b=true}}", "{max_depth=2,max_nodes=5}", `{"a":{"b":true}}`, true},
		{"object keys", "{a={b=true}}", "{max_nodes=4}", "", false},
		{"array depth", "{{true}}", "{max_depth=2}", "[[true]]", true},
		{"array depth overflow", "{{true}}", "{max_depth=1}", "", false},
		{"object depth overflow", "{a={b=true}}", "{max_depth=1}", "", false},
		{"unicode boundary", `"é"`, "{max_bytes=4}", `"é"`, true},
		{"unicode serialized overflow", `"é"`, "{max_bytes=3}", "", false},
		{"raw string overflow", `"éé"`, "{max_bytes=3}", "", false},
		{"escaped boundary", "string.char(0)", "{max_bytes=8}", `"\u0000"`, true},
		{"escaped overflow", "string.char(0)", "{max_bytes=7}", "", false},
		{"key boundary", `{["é"]="é"}`, "{max_bytes=11}", `{"é":"é"}`, true},
		{"key serialized overflow", `{["é"]="é"}`, "{max_bytes=10}", "", false},
		{"key raw overflow", `{["é"]="é"}`, "{max_bytes=3}", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			L := jsonFixture(t)
			err := L.DoString(`encoded=wraith.json.encode(` + test.value + `,` + test.limits + `)`)
			if (err == nil) != test.valid {
				t.Fatalf("encode succeeded = %t, want %t: %v", err == nil, test.valid, err)
			}
			if test.valid && L.GetGlobal("encoded").String() != test.want {
				t.Fatalf("encoded = %q, want %q", L.GetGlobal("encoded").String(), test.want)
			}
		})
	}
}

// TestJSONEncodeLimitsPreserveDefaultsAndContainerKinds leaves unrelated codec calls unchanged.
func TestJSONEncodeLimitsPreserveDefaultsAndContainerKinds(t *testing.T) {
	L := jsonFixture(t)
	if err := L.DoString(`local j = wraith.json
local value = j.decode('{"array":[],"object":{},"null":null}')
local expected = '{"array":[],"null":null,"object":{}}'
assert(j.encode(value) == expected and j.encode(value, nil) == expected and j.encode(value, {}) == expected)
assert(j.encode(value, { max_depth = 32, max_nodes = 16384, max_bytes = 1048576 }) == expected)
local copy = j.decode(j.encode(value, { max_depth = 1, max_nodes = 7, max_bytes = #expected }))
assert(copy.null == j.null and j.encode(copy.array) == "[]" and j.encode(copy.object) == "{}")
assert(not pcall(j.encode, value, { max_nodes = 1 }))
assert(j.encode(value) == expected)
local deep = true
for _ = 1, 32 do
	deep = { deep }
end
assert(j.encode(deep, { max_depth = 32 }) == j.encode(deep))
assert(not pcall(j.encode, { deep }, { max_depth = 32 }))
local broad = {}
for index = 1, 16383 do
	broad[index] = false
end
assert(j.encode(broad, { max_nodes = 16384 }) == j.encode(broad))
broad[16384] = false
assert(not pcall(j.encode, broad, { max_nodes = 16384 }))
local large = string.rep("x", 1048574)
assert(#j.encode(large, { max_bytes = 1048576 }) == 1048576)
assert(not pcall(j.encode, large .. "x", { max_bytes = 1048576 }))
assert(not pcall(j.encode, large .. "x") and not pcall(j.decode, '"' .. large .. 'x"'))
assert(#j.decode(j.encode(large .. "x", { max_bytes = 8388608 }), { max_bytes = 8388608 }) == #large + 1)
local most = j.encode(broad, { max_nodes = 131072 })
assert(not pcall(j.decode, most) and #j.decode(most, { max_nodes = 131072 }) == 16384)
assert(not pcall(j.decode, "[1,2]", { max_nodes = 2 }) and not pcall(j.decode, "[[1]]", { max_depth = 1 }))`); err != nil {
		t.Fatal(err)
	}
}

// TestJSONEncodeLimitsApplyInsideObservers rejects dense input without exhausting the callback deadline.
func TestJSONEncodeLimitsApplyInsideObservers(t *testing.T) {
	r := openTestRuntime(t, `assert(wraith.capabilities.json_encode_limits)
wraith.events.on("test.capture", function(ctx)
	local ok, encoded = pcall(wraith.json.encode, ctx.data, { max_depth = 16, max_nodes = 4096, max_bytes = 131072 })
	if not ok then
		wraith.notify("rejected: " .. encoded)
	else
		wraith.notify("accepted")
	end
end)
wraith.commands.create("ping", function()
	wraith.notify("pong")
end)`)
	for _, count := range []int{4095, 4096} {
		values := make([]any, count)
		for index := range values {
			values[index] = index
		}
		pending, err := r.Submit("", "test.capture", map[string]any{"data": values}, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || len(r.Diagnostics()) != 0 || len(result.Effects) != 1 || result.Effects[0].Name != "notify" {
			t.Fatalf("observer count %d: %+v, %v", count, result, r.Diagnostics())
		}
		wanted := "accepted"
		if count == 4096 {
			wanted = "rejected: "
		}
		if !strings.HasPrefix(result.Effects[0].Argument, wanted) || count == 4096 && !strings.Contains(result.Effects[0].Argument, "json.encode: value exceeds") {
			t.Fatalf("observer count %d: %+v", count, result)
		}
	}
	pending, err := r.Submit(r.Manifest().Commands[0].Callback, "", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "pong" {
		t.Fatalf("observer limits blocked actor: %+v", result)
	}
}

// TestJSONIsWrittenToBeRead keeps characters people know, orders keys and indents where a caller asks for it.
func TestJSONIsWrittenToBeRead(t *testing.T) {
	openTestRuntime(t, `
local j = wraith.json
local value = { b = "<a> & 'b'\n", a = { 1, true, j.null }, c = j.array(), d = {} }
assert(j.encode(value) == [[{"a":[1,true,null],"b":"<a> & 'b'\n","c":[],"d":{}}]])
assert(j.encode(value, { indent = 2 }) == [[{
  "a": [
    1,
    true,
    null
  ],
  "b": "<a> & 'b'\n",
  "c": [],
  "d": {}
}]])
assert(j.encode("x", { indent = 8 }) == '"x"')`)
}
