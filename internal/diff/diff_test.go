package diff

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestUnifiedWritesTheHunksOfAChange compares texts whose hunks are known: a line changed in the middle, two
// changes far apart, a new file, an emptied one and a last line that lost its line end.
func TestUnifiedWritesTheHunksOfAChange(t *testing.T) {
	ten := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	for name, c := range map[string]struct {
		before, after, want string
		added, removed      int
	}{
		"equal":       {ten, ten, "", 0, 0},
		"one line":    {ten, strings.Replace(ten, "5\n", "five\n", 1), "@@ -4,3 +4,3 @@\n 4\n-5\n+five\n 6", 1, 1},
		"far apart":   {ten, "one\n2\n3\n4\n5\n6\n7\n8\n9\n10\nend\n", "@@ -1,2 +1,2 @@\n-1\n+one\n 2\n@@ -10,1 +10,2 @@\n 10\n+end", 2, 1},
		"new file":    {"", "a\nb\n", "@@ -0,0 +1,2 @@\n+a\n+b", 2, 0},
		"emptied":     {"a\nb\n", "", "@@ -1,2 +0,0 @@\n-a\n-b", 0, 2},
		"no line end": {"a\nb\n", "a\nb", "@@ -1,2 +1,2 @@\n a\n-b\n+b\n\\ no newline at end of file", 1, 1},
	} {
		text, added, removed := Unified(c.before, c.after, 1)
		if text != c.want || added != c.added || removed != c.removed {
			t.Errorf("%s: +%d -%d\n%s", name, added, removed, text)
		}
	}
}

// TestUnifiedAppliesWithPatch turns random texts into each other and applies what Unified wrote with patch: the
// result must be the other text, whether the search found the shortest edit or gave up on texts too far apart.
func TestUnifiedAppliesWithPatch(t *testing.T) {
	patch, err := exec.LookPath("patch")
	if err != nil {
		t.Skip("patch is not installed")
	}
	random := rand.New(rand.NewSource(7))
	text := func(count, words int) string {
		var b strings.Builder
		for range count {
			b.WriteString("line " + string(rune('a'+random.Intn(words))) + "\n")
		}
		return b.String()
	}
	for round, size := range []int{0, 1, 3, 12, 40, 200, 2400} {
		before, after := text(size, 6), text(size+random.Intn(5), 6)
		if size == 2400 {
			before, after = text(size, 26), text(size, 26)
		}
		unified, _, _ := Unified(before, after, 3)
		directory := t.TempDir()
		file := filepath.Join(directory, "text")
		if err := os.WriteFile(file, []byte(before), 0600); err != nil {
			t.Fatal(err)
		}
		if unified != "" {
			apply := exec.Command(patch, "--quiet", "--no-backup-if-mismatch", file)
			apply.Stdin = strings.NewReader("--- text\n+++ text\n" + unified + "\n")
			if out, err := apply.CombinedOutput(); err != nil {
				t.Fatalf("round %d: patch refused the hunks: %v\n%s\n%s", round, err, out, unified)
			}
		}
		got, err := os.ReadFile(file)
		if err != nil || string(got) != after {
			t.Fatalf("round %d: the hunks do not lead to the other text: %v", round, err)
		}
	}
}
