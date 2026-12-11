package ui

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

const branchAge = time.Second

// branchName is the git branch of the working directory as a status line names it: read again once it is a
// second old, so a checkout in a shell shows without the status asking git on every step.
func (a *App) branchName() string {
	if now := time.Now(); a.branchRead.IsZero() || now.Sub(a.branchRead) >= branchAge {
		a.branch, a.branchRead = gitBranch(a.runDirectory()), now
	}
	return a.branch
}

// gitBranch reads the branch a directory's repository is on from its HEAD, without running git: the branch's
// name, the first seven characters of a detached commit, or nothing where there is no repository.
func gitBranch(directory string) string {
	for dir := directory; dir != ""; {
		if head := gitHead(filepath.Join(dir, ".git")); head != "" {
			if name, ok := strings.CutPrefix(head, "ref: refs/heads/"); ok {
				return name
			}
			if _, named := strings.CutPrefix(head, "ref: "); named {
				return ""
			}
			return head[:min(7, len(head))]
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// gitHead is the first line of a repository's HEAD. a worktree or a submodule has a file in place of the
// directory, which names where its own HEAD is.
func gitHead(git string) string {
	info, err := os.Stat(git)
	if err != nil {
		return ""
	}
	if !info.IsDir() {
		pointer, err := os.ReadFile(git)
		if err != nil {
			return ""
		}
		target, ok := strings.CutPrefix(strings.TrimSpace(string(pointer)), "gitdir: ")
		if !ok {
			return ""
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(git), target)
		}
		git = target
	}
	head, err := os.ReadFile(filepath.Join(git, "HEAD"))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(head), "\n")
	return strings.TrimSpace(line)
}
