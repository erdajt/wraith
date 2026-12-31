package config

import "testing"

// TestAColorIsWrittenAsItsEscapeCode for text and for what is behind it, and one that is none writes nothing.
func TestAColorIsWrittenAsItsEscapeCode(t *testing.T) {
	for color, want := range map[string][2]string{
		"#010aFf": {"38;2;1;10;255", "48;2;1;10;255"}, "": {}, "#12345": {}, "#12345g": {}, "+123456": {}, "#+12345": {},
	} {
		if text, behind := ColorCode(color, false), ColorCode(color, true); text != want[0] || behind != want[1] {
			t.Errorf("%q is written %q and %q", color, text, behind)
		}
	}
}
