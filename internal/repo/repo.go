package repo

import (
	"errors"
	"fmt"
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

// Head returns the full commit HEAD of the git working tree dir stands at; it fails with git's message when git cannot
// read it, as outside a repository or before the first commit.
func Head(dir string) (string, error) {
	return git(dir, "rev-parse", "--verify", "HEAD")
}

// CheckWorktree refuses dir when it is not a git working tree of its own, belongs to a repository other than the one
// whose main tree is main, or does not stand on branch.
func CheckWorktree(dir, main, branch string) error {
	// git in a directory without its own .git answers for the repository above it.
	if !exists(filepath.Join(dir, ".git")) {
		return fmt.Errorf("no working tree at %s", dir)
	}
	owner, err := Main(dir)
	if err != nil {
		return err
	}
	if owner != canonical(main) {
		return fmt.Errorf("the working tree at %s belongs to the repository at %s, not %s", dir, owner, main)
	}
	// Full refs: --short names a branch heads/<name> when a tag has its name.
	out, err := git(dir, "symbolic-ref", "-q", "HEAD")
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return fmt.Errorf("the working tree at %s has a detached HEAD, not %s", dir, branch)
	case err != nil:
		return err
	}
	if out != "refs/heads/"+branch {
		return fmt.Errorf("the working tree at %s is on %s, not on %s", dir, strings.TrimPrefix(out, "refs/heads/"), branch)
	}
	return nil
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("git %s in %s: %s: %w", strings.Join(args, " "), dir, msg, err)
		}
		return "", fmt.Errorf("git %s in %s: %w", strings.Join(args, " "), dir, err)
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
