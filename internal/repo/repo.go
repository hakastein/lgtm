package repo

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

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

// Main returns the main working tree of the repository dir is in, or dir's Root outside git. It reads the common git
// directory's config as git does: a bare repository is refused, then core.worktree names the main tree, then a common
// directory named .git has it as its parent; any other linked worktree is refused. It also fails when .git cannot be read.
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
		bare, _, err := mainTreeOf(dotgit)
		if err != nil {
			return "", err
		}
		if bare {
			return "", bareError(root, dotgit)
		}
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
	bare, tree, err := mainTreeOf(common)
	switch {
	case err != nil:
		return "", err
	case bare:
		return "", bareError(root, common)
	case tree != "":
		return canonical(tree), nil
	case filepath.Base(common) == ".git":
		return canonical(filepath.Dir(common)), nil
	}
	return "", fmt.Errorf("the working tree at %s is a linked worktree of %s, which has no main working tree: lgtm keeps a run and its settings in a repository's main tree", root, common)
}

// mainTreeOf reads the config of the common git directory common: whether the repository is bare, and the absolute
// main tree core.worktree names, empty when unset.
func mainTreeOf(common string) (bare bool, tree string, err error) {
	out, err := git(common, "config", "--file", filepath.Join(common, "config"), "-z", "--type=bool-or-str", "--get-regexp", `^core\.(bare|worktree)$`)
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return false, "", nil
	case err != nil:
		return false, "", err
	}
	for _, entry := range strings.Split(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		switch key {
		case "core.bare":
			bare = value == "true"
		case "core.worktree":
			tree = filepath.FromSlash(value)
			if !filepath.IsAbs(tree) {
				tree = filepath.Join(common, tree)
			}
			tree = filepath.Clean(tree)
		}
	}
	return bare, tree, nil
}

func bareError(root, common string) error {
	return fmt.Errorf("%s belongs to the bare repository %s, which has no main working tree: lgtm keeps a run and its settings in a repository's main tree", root, common)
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
	treeGit, err := commonDir(dir)
	if err != nil {
		return err
	}
	runGit, err := commonDir(main)
	if err != nil {
		return err
	}
	if treeGit != runGit {
		return fmt.Errorf("the working tree at %s belongs to the repository at %s, not to the run's at %s", dir, treeGit, main)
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

var localEnvVars = sync.OnceValue(func() map[string]bool {
	vars := map[string]bool{}
	out, _ := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	for _, name := range strings.Fields(string(out)) {
		vars[name] = true
	}
	return vars
})

// lgtm selects a repository by its directory alone, so variables such as GIT_DIR are removed from git's environment.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	local := localEnvVars()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !local[name] {
			cmd.Env = append(cmd.Env, kv)
		}
	}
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
