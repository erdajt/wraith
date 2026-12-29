package markdown

import (
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/editor"
)

// TestBlocksAreTheOnesShown finds the same blocks in a text as the conversation draws, however its fences are written.
func TestBlocksAreTheOnesShown(t *testing.T) {
	for name, c := range map[string]struct {
		source string
		texts  []string
	}{
		"plain":           {"a\n```sh\nls\n```\nb\n~~~\nx\n~~~", []string{"ls\n", "x\n"}},
		"windows":         {"a\r\n```sh\r\nls\r\npwd\r\n```\r\nb\r\n", []string{"ls\npwd\n"}},
		"a tab":           {"```sh\tone\nls\n```\t\nb", []string{"ls\n"}},
		"an indent":       {"   ```sh\nls\n   ```\n    ```\nb", []string{"ls\n"}},
		"an indented end": {"```sh\nls\n    ```\n```\nb", []string{"ls\n    ```\n"}},
		"a tab inside":    {"```sh\ncat > f <<-E\n\t```\n  \t```\n\tE\n```\nb", []string{"cat > f <<-E\n\t```\n  \t```\n\tE\n"}},
		"a longer fence":  {"````md\n```sh\nls\n```\n`````\nb", []string{"```sh\nls\n```\n"}},
		"another mark":    {"```\n~~~\n```\nb", []string{"~~~\n"}},
		"text after mark": {"```sh\nls\n``` no\n```\nb", []string{"ls\n``` no\n"}},
		"empty":           {"```\n```\nb", []string{"\n"}},
	} {
		blocks := editor.Blocks(c.source)
		rows, _ := Render(c.source, 80, config.Palette{}, -1)
		if len(blocks) != len(c.texts) {
			t.Errorf("%s: %+v", name, blocks)
			continue
		}
		for i, block := range blocks {
			if block.Text != c.texts[i] {
				t.Errorf("%s: %q", name, block.Text)
			}
		}
		for _, row := range rows {
			inside := -1
			for i, block := range blocks {
				if row.Source+1 >= block.First && row.Source+1 <= block.Last {
					inside = i
				}
			}
			if row.Block != inside {
				t.Errorf("%s: line %d is drawn in block %d and listed in %d", name, row.Source+1, row.Block, inside)
			}
		}
	}

	if open := editor.Blocks("```sh\nls"); len(open) != 0 {
		t.Errorf("an open block is listed: %+v", open)
	}
}
