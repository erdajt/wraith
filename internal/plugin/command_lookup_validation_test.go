package plugin

import (
	"strings"
	"testing"
)

// TestCommandLookupValidationRejectsForgedShapes keeps structural alias syntax separate from catalog authority.
func TestCommandLookupValidationRejectsForgedShapes(t *testing.T) {
	base := CommandCall{
		Binding:   CommandBinding{Kind: "plugin", Name: "probe", LookupName: "Probe", Callback: "callback", Owner: "owner", Lease: "lease"},
		TypedName: "Probe", Origin: "action", SourceOrigin: "action",
	}
	for _, test := range []struct {
		name   string
		change func(*CommandCall)
	}{
		{"missing lookup", func(call *CommandCall) { call.Binding.LookupName = "" }},
		{"invalid lookup", func(call *CommandCall) { call.Binding.LookupName, call.TypedName = "bad name", "bad name" }},
		{"long lookup", func(call *CommandCall) {
			call.Binding.LookupName, call.TypedName = strings.Repeat("A", 81), strings.Repeat("A", 81)
		}},
		{"plugin punctuation", func(call *CommandCall) { call.Binding.LookupName, call.TypedName = "?", "?" }},
		{"native mismatch", func(call *CommandCall) {
			call.Binding = CommandBinding{Kind: "native", Name: "q", LookupName: "Q"}
			call.TypedName = "Q"
		}},
		{"action suffix", func(call *CommandCall) { call.Bang, call.TypedName = true, "Probe!" }},
		{"literal optional bang", func(call *CommandCall) {
			call.Binding.LookupName, call.TypedName, call.Bang = "Literal!", "Literal!", true
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			call := base
			test.change(&call)
			if call.Validate() == nil {
				t.Fatal("malformed lookup metadata passed structural validation")
			}
		})
	}
	for _, token := range []string{"Probe", "Literal!"} {
		call := base
		call.Binding.LookupName, call.TypedName = token, token
		if err := call.Validate(); err != nil {
			t.Fatalf("valid literal lookup failed syntax validation: %v", err)
		}
	}
}
