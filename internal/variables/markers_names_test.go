package variables

import (
	"strings"
	"testing"
)

// TestAMissingVariableNamesTheOnesThereAre tells a model that reached for a name nobody set what it can use
// instead, and says nothing about references, with no made-up name, where no variable is set.
func TestAMissingVariableNamesTheOnesThereAre(t *testing.T) {
	empty := NewSnapshot(nil, nil)
	if _, err := empty.Validate("nmap wraith::TARGET_DOMAIN", true); err == nil || !strings.Contains(err.Error(), "no variables are set") {
		t.Fatalf("an empty set did not say it is empty: %v", err)
	}
	if text, err := empty.Instructions(); err != nil || text != "" {
		t.Fatalf("a model was told about references with no variable set: %q %v", text, err)
	}
	set := NewSnapshot([]Entry{{Name: "HOST", Value: "private.example"}}, nil)
	if _, err := set.Validate("nmap wraith::TARGET_DOMAIN", true); err == nil || !strings.Contains(err.Error(), "the only variables are wraith::HOST") {
		t.Fatalf("the variables there are were not named: %v", err)
	}
	if text, _ := set.Instructions(); !strings.Contains(text, "wraith::HOST") || strings.Contains(text, "TARGET_DOMAIN") || strings.Contains(text, "private.example") {
		t.Fatalf("the instructions name something other than the user's own variables: %q", text)
	}
	if shown := set.Streamed("see wraith::OTHER and wraith::HO"); shown != len("see wraith::OTHER and ") {
		t.Fatalf("a reference still being written was not held back, or an unknown name was: %d", shown)
	}
}
