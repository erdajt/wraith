package variables

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// TestWhatIsHiddenIsHiddenEverywhere hides the value of one conversation in another, and in a copy taken before.
func TestWhatIsHiddenIsHiddenEverywhere(t *testing.T) {
	hidden := &Hidden{}
	first := NewSnapshot([]Entry{{Name: "HOST", Value: "one.example"}}, nil).Within(hidden)
	before := first
	if got := first.Redact("one.example two.example"); got != "wraith::HOST two.example" {
		t.Fatal(got)
	}

	second := NewSnapshot([]Entry{{Name: "HOST", Value: "two.example"}, {Name: "SAME", Value: "one.example"}}, nil).Within(hidden)
	if got := before.Redact("one.example two.example"); got != "wraith::HOST wraith::HOST" || !before.Contains("two.example") {
		t.Fatalf("a copy taken before does not hide a later value: %q", got)
	}
	if got := second.Redact("one.example"); got != "wraith::SAME" {
		t.Fatalf("a value stands under a name that cannot be filled in here: %q", got)
	}
	if text, _ := first.Expand("wraith::HOST"); text != "one.example" {
		t.Fatalf("a conversation was given the value of another: %q", text)
	}

	NewSnapshot(nil, nil).Within(hidden)
	if second = NewSnapshot(nil, nil).Within(hidden); second.Redact("one.example") != "wraith::HOST" {
		t.Fatal("a value that is not used any more was shown")
	}
}

// TestValuesAreHiddenWhileTextsAre hides from several goroutines what others look for.
func TestValuesAreHiddenWhileTextsAre(t *testing.T) {
	hidden := &Hidden{}
	reader := NewSnapshot([]Entry{{Name: "OWN", Value: "own.example"}}, nil).Within(hidden)
	var work sync.WaitGroup
	for i := range 8 {
		work.Add(1)
		go func() {
			defer work.Done()
			for j := range 50 {
				value := fmt.Sprintf("value-%d-%d.example", i, j)
				NewSnapshot([]Entry{{Name: "VALUE", Value: value}}, nil).Within(hidden)
				if got := reader.Redact(value + " own.example"); strings.Contains(got, ".example") {
					t.Errorf("shown: %q", got)
				}
			}
		}()
	}
	work.Wait()
}
