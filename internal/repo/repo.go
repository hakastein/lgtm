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

// Main returns the main working tree of the repository dir is in, or dir's Root outside git: the tree core.worktree
// names, otherwise the directory whose .git is the repository's git directory or a gitdir: file naming it. A submodule
// and a separate git directory's checkout are their own main tree; a bare repository's is the directory whose .git
// names it, which is not a checkout. It fails when the repository names no main tree, a bare one included when no
// parent directory's .git names it.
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
		return mainTreeIn(root, dotgit)
	}
	// A linked worktree, a submodule and a separate git directory's checkout have a `gitdir:` file for .git.
	gitdir, err := gitdirOf(root)
	if err != nil {
		return "", err
	}
	// Only a linked worktree's git directory has a commondir.
	data, err := os.ReadFile(filepath.Join(gitdir, "commondir"))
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
	return mainTreeIn(root, filepath.Clean(common))
}

func mainTreeIn(root, common string) (string, error) {
	bare, tree, err := mainTreeOf(common)
	switch {
	case err != nil:
		return "", err
	case tree != "":
		return canonical(tree), nil
	}
	if parent := filepath.Dir(common); namesRepository(parent, common) {
		return canonical(parent), nil
	}
	if bare {
		return "", fmt.Errorf("%s belongs to the bare repository %s, which has no main working tree: lgtm keeps a run and its settings in a repository's main tree", root, common)
	}
	return "", fmt.Errorf("the working tree at %s is a linked worktree of %s, which has no main working tree: lgtm keeps a run and its settings in a repository's main tree", root, common)
}

func namesRepository(dir, common string) bool {
	want, err := os.Stat(common)
	if err != nil {
		return false
	}
	dotgit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotgit)
	if err != nil {
		return false
	}
	if info.IsDir() {
		return os.SameFile(info, want)
	}
	gitdir, err := gitdirOf(dir)
	if err != nil {
		return false
	}
	named, err := os.Stat(gitdir)
	return err == nil && os.SameFile(named, want)
}

func gitdirOf(dir string) (string, error) {
	dotgit := filepath.Join(dir, ".git")
	data, err := os.ReadFile(dotgit)
	if err != nil {
		return "", err
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return "", errors.New(dotgit + ": no gitdir line")
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(dir, gitdir)
	}
	return gitdir, nil
}

func mainTreeOf(common string) (bare bool, tree string, err error) {
	file := filepath.Join(common, "config")
	out, err := configValue(common, "--file", file, "--includes", "--type=bool", "--get", "core.bare")
	if err != nil {
		return false, "", err
	}
	if out == "true" {
		return true, "", nil
	}
	out, err = configValue(common, "--file", file, "--includes", "--get", "core.worktree")
	if err != nil || out == "" {
		return false, "", err
	}
	tree = filepath.FromSlash(out)
	if !filepath.IsAbs(tree) {
		tree = filepath.Join(common, tree)
	}
	return false, filepath.Clean(tree), nil
}

// git config exits 1 for an unset key.
func configValue(dir string, args ...string) (string, error) {
	out, err := git(dir, append([]string{"config"}, args...)...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return out, err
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
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("no working tree at %s: %w", dir, err)
	}
	// --show-toplevel prints the path with symlinks resolved.
	if resolved, err := filepath.EvalSymlinks(dir); err != nil || filepath.FromSlash(top) != resolved {
		return fmt.Errorf("no working tree at %s; git takes it as part of the tree at %s", dir, top)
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

// git runs git in dir with git's repository-local variables removed, as an inherited GIT_DIR overrides -C; GIT_CONFIG*
// stay, as they carry configuration such as safe.directory, not a repository.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	local := localEnvVars()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !local[name] || strings.HasPrefix(name, "GIT_CONFIG") {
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
