package tea

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestShrinkingFramePreservesLastCellAndClearsOnlyBelow(t *testing.T) {
	for _, tt := range []struct {
		name   string
		alt    bool
		height int
		frame  string
		tail   string
	}{
		{"full alternate", true, 2, "first\nend↓3", "end↓3\x1b[2;H"},
		{"short alternate", true, 4, "first\nend↓3", "end↓3\x1b[3;1H\x1b[J\x1b[2;H"},
		{"skipped final row", true, 4, "first\nold22", "\x1b[3;1H\x1b[J\x1b[2;H"},
		{"unknown height unchanged", true, 0, "first\nend↓3", "end↓3\x1b[J\x1b[2;H"},
		{"inline unchanged", false, 2, "first\nend↓3", "end↓3\x1b[J\r"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			r := newRenderer(&output, false, 60).(*standardRenderer)
			r.width, r.height, r.altScreenActive = 5, 3, tt.alt
			r.write("old11\nold22\nold33")
			r.flush()
			output.Reset()
			r.height = tt.height
			r.write(tt.frame)
			r.flush()
			if got := output.String(); !strings.HasSuffix(got, tt.tail) {
				t.Fatalf("frame cleanup %q, want suffix %q", got, tt.tail)
			}
			if tt.name == "full alternate" && strings.Contains(output.String(), ansi.EraseScreenBelow) {
				t.Fatal("full-height shrink erased the bottom-right cell")
			}
		})
	}
}
