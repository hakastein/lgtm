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

// Main returns the main working tree of the repository dir is in, or dir's Root outside git. It fails for a linked
// worktree of a repository with no main working tree, as a bare one, and when .git cannot be read.
func Main(dir string) (string, error) {
	root, inGit := Root(dir)
	if !inGit {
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
	// A linked worktree, a submodule and a separate git directory's checkout have a `gitdir:` file for .git.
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
	// Only a linked worktree's git directory has a commondir.
	data, err = os.ReadFile(filepath.Join(gitdir, "commondir"))
	if errors.Is(err, os.ErrNotExist) {
		return root, nil
	}
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(string(data))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitdir, common)
	}
	common = filepath.Clean(common)
	if filepath.Base(common) == ".git" {
		return canonical(filepath.Dir(common)), nil
	}
	// A submodule's git directory names its main tree in core.worktree.
	tree, err := git(common, "config", "--file", filepath.Join(common, "config"), "--get", "core.worktree")
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return "", fmt.Errorf("the working tree at %s is a linked worktree of %s, which has no main working tree: lgtm keeps a run and its settings in a repository's main tree", root, common)
	case err != nil:
		return "", err
	}
	tree = filepath.FromSlash(tree)
	if !filepath.IsAbs(tree) {
		tree = filepath.Join(common, tree)
	}
	return canonical(filepath.Clean(tree)), nil
}

// commonDir returns the absolute common git directory of the repository dir is in; it fails with git's message.
func commonDir(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return canonical(filepath.FromSlash(out)), nil
}

// Head returns the full commit HEAD of the git working tree dir stands at; it fails with git's message when git cannot
// read it, as outside a repository or before the first commit.
func Head(dir string) (string, error) {
	return git(dir, "rev-parse", "--verify", "HEAD")
}

// CheckWorktree refuses dir when it is not a git working tree of its own, belongs to a repository other than the one
// whose main tree is main, or does not stand on branch. Two trees belong to one repository when they share the
// common git directory.
func CheckWorktree(dir, main, branch string) error {
	// git in a directory without its own .git answers for the repository above it.
	if !exists(filepath.Join(dir, ".git")) {
		return fmt.Errorf("no working tree at %s", dir)
	}
	owner, err := commonDir(dir)
	if err != nil {
		return err
	}
	run, err := commonDir(main)
	if err != nil {
		return err
	}
	if owner != run {
		return fmt.Errorf("the working tree at %s belongs to the repository at %s, not to the run's at %s", dir, owner, main)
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
