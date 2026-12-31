package config

import "testing"

// TestAColorIsWrittenAsItsEscapeCode for text and for what is behind it, and one that is none writes nothing.
func TestAColorIsWrittenAsItsEscapeCode(t *testing.T) {
	for color, want := range map[string][2]string{
		"#010aFf": {"38;2;1;10;255", "48;2;1;10;255"}, "": {}, "#12345": {}, "#12345g": {}, "+123456": {}, "#+12345": {},
		"default": {"39", "49"}, "0": {"30", "40"}, "7": {"37", "47"}, "8": {"90", "100"}, "15": {"97", "107"},
		"16": {}, "07": {}, "-1": {}, "red": {},
	} {
		if text, behind := ColorCode(color, false), ColorCode(color, true); text != want[0] || behind != want[1] {
			t.Errorf("%q is written %q and %q", color, text, behind)
		}
		if ValidColor(color) != (want[0] != "") {
			t.Errorf("%q is taken for a color or refused as one", color)
		}
	}
}
