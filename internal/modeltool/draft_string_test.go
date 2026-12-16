package modeltool

import (
	"testing"
	"unicode/utf8"
)

func TestDraftStringDecodesOnlyCompletedRunes(t *testing.T) {
	segments := [][2]string{{"A", "A"}, {"é", "é"}, {`\n`, "\n"}, {`\uD83D\uDC7B`, "👻"}, {`\"`, `"`}, {`\\`, `\`}, {`\/`, "/"}, {`\b`, "\b"}, {`\f`, "\f"}, {`\r`, "\r"}, {`\t`, "\t"}, {`\u0000`, "\x00"}, {"�", "�"}}
	rawPrefix, textPrefix := `"`, ""
	for _, segment := range segments {
		for i := 0; i <= len(segment[0]); i++ {
			raw := rawPrefix + segment[0][:i]
			want := textPrefix
			if i == len(segment[0]) {
				want += segment[1]
			}
			got, used, err := decodeDraftString(raw)
			if err != nil || got.Complete || got.Text != want || used != len(raw) || !utf8.ValidString(got.Text) {
				t.Fatalf("prefix %q: %+v, used=%d, %v; want %q", raw, got, used, err, want)
			}
		}
		rawPrefix += segment[0]
		textPrefix += segment[1]
		raw := rawPrefix + `" trailing`
		got, used, err := decodeDraftString(raw)
		if err != nil || !got.Complete || got.Text != textPrefix || used != len(rawPrefix)+1 {
			t.Fatalf("complete %q: %+v, used=%d, %v", raw, got, used, err)
		}
	}
}

func TestDraftStringRejectsIrreparablePrefixes(t *testing.T) {
	for _, raw := range []string{"", "null", `"\x`, `"\uG`, `"\uD8x`, `"\uDC`, `"\uD800x`, `"\uD800\x`, `"\uD800\u0`, `"\uD800\uD800`, "\"\x00", "\"\xff", "\"\xe0\x80", "\"\xc2x"} {
		if _, _, err := decodeDraftString(raw); err == nil {
			t.Errorf("accepted invalid prefix %q", raw)
		}
	}
}
