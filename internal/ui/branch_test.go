package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// TestGitBranchReadsWhatHeadSays names a branch, a commit checked out on its own and a worktree whose
// repository is elsewhere, from any directory below, and nothing where there is no repository.
func TestGitBranchReadsWhatHeadSays(t *testing.T) {
	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "on", ".git", "HEAD"), "ref: refs/heads/feat/recon\n")
	write(filepath.Join(root, "on", "deep", "er", "file"), "")
	write(filepath.Join(root, "detached", ".git", "HEAD"), "0123456789abcdef0123456789abcdef01234567\n")
	write(filepath.Join(root, "store", "worktrees", "tree", "HEAD"), "ref: refs/heads/hotfix\n")
	write(filepath.Join(root, "tree", ".git"), "gitdir: ../store/worktrees/tree\n")
	write(filepath.Join(root, "broken", ".git"), "not a pointer\n")

	for directory, want := range map[string]string{
		"on":              "feat/recon",
		"on/deep/er":      "feat/recon",
		"detached":        "0123456",
		"tree":            "hotfix",
		"broken":          "",
		"store/worktrees": "",
	} {
		if got := gitBranch(filepath.Join(root, directory)); got != want {
			t.Errorf("%s is on %q, not %q", directory, got, want)
		}
	}
}
