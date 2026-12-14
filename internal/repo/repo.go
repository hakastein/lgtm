package repo

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/hakastein/lgtm/internal/settings"
)

var Markers = []string{settings.FileName, settings.LocalFileName, ".lgtm"}

func Root(dir string) (root string, git bool) {
	dir = canonical(dir)
	for d := dir; ; {
		if exists(filepath.Join(d, ".git")) {
			return d, true
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	for d := dir; ; {
		for _, marker := range Markers {
			if exists(filepath.Join(d, marker)) {
				return d, false
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return dir, false
		}
		d = parent
	}
}

// A linked worktree shares the run of its main tree.
func Main(dir string) (string, error) {
	root, git := Root(dir)
	if !git {
		return root, nil
	}
	dotgit := filepath.Join(root, ".git")
	info, err := os.Stat(dotgit)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return root, nil
	}
	// A linked worktree's .git is a `gitdir:` file, not a directory.
	data, err := os.ReadFile(dotgit)
	if err != nil {
		return "", err
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return "", errors.New(dotgit + ": no gitdir line")
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(root, gitdir)
	}
	common := gitdir
	if data, err := os.ReadFile(filepath.Join(gitdir, "commondir")); err == nil {
		common = strings.TrimSpace(string(data))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitdir, common)
		}
	}
	return canonical(filepath.Dir(filepath.Clean(common))), nil
}

// Head returns the current branch name ("HEAD" when detached) and commit SHA of a git working tree.
// Returns empty strings when dir has no commits yet.
func Head(dir string) (branch, commit string, err error) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", "", nil
	}
	commit = strings.TrimSpace(string(out))
	b, err := exec.Command("git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return "HEAD", commit, nil
	}
	return strings.TrimSpace(string(b)), commit, nil
}

// BranchCommit returns the commit SHA of refs/heads/<branch>, or empty string if the branch does not exist.
func BranchCommit(dir, branch string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--verify", "refs/heads/"+branch).Output()
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(string(out)), nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
