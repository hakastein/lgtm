package repo_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/repo"
)

func real(t *testing.T, path string) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	return path
}

func TestMainOfALinkedWorktreeIsTheMainTree(t *testing.T) {
	main := t.TempDir()
	git(t, main, "init", "-q")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	tree := filepath.Join(main, ".lgtm", "worktrees", "T-1")
	git(t, main, "worktree", "add", "-q", tree)
	sub := filepath.Join(tree, "pkg")
	require.NoError(t, os.MkdirAll(sub, 0o755))

	got, err := repo.Main(sub)
	require.NoError(t, err)
	assert.Equal(t, real(t, main), real(t, got))

	root, inGit := repo.Root(sub)
	assert.True(t, inGit)
	assert.Equal(t, real(t, tree), real(t, root))
}

func TestOutsideGitTheRunBelongsToTheNearestDirectoryWithItsFiles(t *testing.T) {
	for _, marker := range repo.Markers {
		t.Run(marker, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(dir, marker), 0o755))
			sub := filepath.Join(dir, "a", "b")
			require.NoError(t, os.MkdirAll(sub, 0o755))

			root, git := repo.Root(sub)
			assert.False(t, git)
			assert.Equal(t, real(t, dir), real(t, root))
			main, err := repo.Main(sub)
			require.NoError(t, err)
			assert.Equal(t, real(t, dir), real(t, main))
		})
	}
}

func TestOutsideGitWithoutRunFilesTheRunBelongsToTheDirectoryItself(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a")
	require.NoError(t, os.Mkdir(dir, 0o755))

	root, git := repo.Root(dir)
	assert.False(t, git)
	assert.Equal(t, real(t, dir), real(t, root))
}

func setHomeWithPersonalDirectory(t *testing.T, home string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".lgtm"), 0o755))
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func assertRunOutsideGit(t *testing.T, want, from string) {
	t.Helper()
	root, inGit := repo.Root(from)
	assert.False(t, inGit)
	assert.Equal(t, real(t, want), real(t, root))
	main, err := repo.Main(from)
	require.NoError(t, err)
	assert.Equal(t, real(t, want), real(t, main))
}

func TestOutsideGitThePersonalDirectoryDoesNotMakeTheHomeDirectoryARun(t *testing.T) {
	home := t.TempDir()
	setHomeWithPersonalDirectory(t, home)
	sub := filepath.Join(home, "a", "b")
	require.NoError(t, os.MkdirAll(sub, 0o755))

	assertRunOutsideGit(t, sub, sub)
}

func TestOutsideGitAnLgtmDirectoryBelowTheHomeDirectoryMakesARun(t *testing.T) {
	home := t.TempDir()
	setHomeWithPersonalDirectory(t, home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "a", ".lgtm"), 0o755))
	sub := filepath.Join(home, "a", "b")
	require.NoError(t, os.MkdirAll(sub, 0o755))

	assertRunOutsideGit(t, filepath.Join(home, "a"), sub)
}

func TestOutsideGitASettingsFileInTheHomeDirectoryMakesItARun(t *testing.T) {
	home := t.TempDir()
	setHomeWithPersonalDirectory(t, home)
	require.NoError(t, os.WriteFile(filepath.Join(home, "lgtm.yaml"), nil, 0o644))
	sub := filepath.Join(home, "a", "b")
	require.NoError(t, os.MkdirAll(sub, 0o755))

	assertRunOutsideGit(t, home, sub)
}

func TestOutsideGitThePersonalDirectoryIsKnownThroughASymlinkedHome(t *testing.T) {
	home := real(t, t.TempDir())
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(home, link); err != nil {
		t.Skipf("cannot create a symlink: %v", err)
	}
	setHomeWithPersonalDirectory(t, link)
	sub := filepath.Join(home, "a", "b")
	require.NoError(t, os.MkdirAll(sub, 0o755))

	assertRunOutsideGit(t, sub, sub)
}

func TestOutsideGitTheSearchForARunGoesOnAboveTheHomeDirectory(t *testing.T) {
	above := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(above, "lgtm.yaml"), nil, 0o644))
	home := filepath.Join(above, "home")
	setHomeWithPersonalDirectory(t, home)
	sub := filepath.Join(home, "a")
	require.NoError(t, os.MkdirAll(sub, 0o755))

	assertRunOutsideGit(t, above, sub)
}

func TestOutsideGitTheHomeDirectoryIsItsOwnRunWhenWorkedInDirectly(t *testing.T) {
	home := t.TempDir()
	setHomeWithPersonalDirectory(t, home)

	assertRunOutsideGit(t, home, home)
}

func TestInsideGitTheRunFilesOfASubdirectoryDoNotMakeARun(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	sub := filepath.Join(dir, "sub")
	require.NoError(t, os.MkdirAll(filepath.Join(sub, ".lgtm"), 0o755))

	root, git := repo.Root(sub)
	assert.True(t, git)
	assert.Equal(t, real(t, dir), real(t, root))
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimRight(string(out), "\r\n")
}

func committedRepository(t *testing.T) string {
	t.Helper()
	dir := real(t, t.TempDir())
	git(t, dir, "init", "-q", "-b", "trunk")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	return dir
}

func submodule(t *testing.T) string {
	t.Helper()
	super := committedRepository(t)
	source := committedRepository(t)
	git(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "sub")
	return filepath.Join(super, "sub")
}

func TestMainOfASubmodulesTreeIsTheTreeItself(t *testing.T) {
	sub := submodule(t)

	got, err := repo.Main(sub)

	require.NoError(t, err)
	assert.Equal(t, sub, got)
}

func TestMainOfALinkedWorktreeOfASubmoduleIsTheSubmodulesTree(t *testing.T) {
	sub := submodule(t)
	tree := filepath.Join(real(t, t.TempDir()), "tree")
	git(t, sub, "worktree", "add", "-q", "-b", "task", tree)

	got, err := repo.Main(tree)

	require.NoError(t, err)
	assert.Equal(t, sub, got)
}

func TestMainOfASeparateGitDirectoryCheckoutIsTheTreeItself(t *testing.T) {
	tree := filepath.Join(real(t, t.TempDir()), "tree")
	gitdir := filepath.Join(real(t, t.TempDir()), "tree.git")
	git(t, t.TempDir(), "init", "-q", "-b", "trunk", "--separate-git-dir", gitdir, tree)

	got, err := repo.Main(tree)

	require.NoError(t, err)
	assert.Equal(t, tree, got)
}

func TestMainOfALinkedWorktreeOfABareRepositoryIsRefusedForWantOfAMainTree(t *testing.T) {
	source := committedRepository(t)
	bare := filepath.Join(real(t, t.TempDir()), "bare.git")
	git(t, source, "clone", "-q", "--bare", source, bare)
	tree := filepath.Join(real(t, t.TempDir()), "tree")
	git(t, bare, "worktree", "add", "-q", "-b", "task", tree)

	got, err := repo.Main(tree)

	assert.Empty(t, got)
	assert.ErrorContains(t, err, "no main working tree")
}

func TestMainOfABareRepositoryNamedDotGitIsTheParentFromItsWorktreeAndFromItsParent(t *testing.T) {
	source := committedRepository(t)
	owner := filepath.Join(real(t, t.TempDir()), "owner")
	git(t, source, "clone", "-q", "--bare", source, filepath.Join(owner, ".git"))
	tree := filepath.Join(real(t, t.TempDir()), "tree")
	git(t, filepath.Join(owner, ".git"), "worktree", "add", "-q", "-b", "task", tree)

	fromWorktree, err := repo.Main(tree)
	require.NoError(t, err)
	assert.Equal(t, owner, fromWorktree)

	fromParent, err := repo.Main(owner)
	require.NoError(t, err)
	assert.Equal(t, owner, fromParent)
}

func TestMainOfABareRepositoryBesideAGitFileIsTheEntryDirectoryFromItAndFromItsWorktrees(t *testing.T) {
	source := committedRepository(t)
	proj := filepath.Join(real(t, t.TempDir()), "proj")
	git(t, source, "clone", "-q", "--bare", source, filepath.Join(proj, ".bare"))
	require.NoError(t, os.WriteFile(filepath.Join(proj, ".git"), []byte("gitdir: ./.bare\n"), 0o644))
	feat := filepath.Join(proj, "feat")
	git(t, proj, "worktree", "add", "-q", feat, "-b", "feat")

	fromEntry, err := repo.Main(proj)
	require.NoError(t, err)
	fromWorktree, err := repo.Main(feat)
	require.NoError(t, err)

	assert.Equal(t, proj, fromEntry)
	assert.Equal(t, proj, fromWorktree)
}

func TestMainOfALinkedWorktreeTakesCoreWorktreeBeforeTheNameOfTheGitDirectory(t *testing.T) {
	base := real(t, t.TempDir())
	tree := filepath.Join(base, "tree")
	gitdir := filepath.Join(base, "store", ".git")
	require.NoError(t, os.Mkdir(filepath.Join(base, "store"), 0o755))
	git(t, base, "init", "-q", "-b", "trunk", "--separate-git-dir", gitdir, tree)
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, base, "--git-dir", gitdir, "config", "core.worktree", tree)
	linked := filepath.Join(base, "linked")
	git(t, tree, "worktree", "add", "-q", "-b", "task", linked)

	got, err := repo.Main(linked)

	require.NoError(t, err)
	assert.Equal(t, tree, got, "not %s, the parent of the git directory", filepath.Join(base, "store"))
}

func TestMainOfALinkedWorktreeTakesCoreWorktreeVerbatimWhateverItsValue(t *testing.T) {
	base := real(t, t.TempDir())
	gitdir := filepath.Join(base, "g")
	tree := filepath.Join(gitdir, "on")
	git(t, base, "init", "-q", "-b", "trunk", "--separate-git-dir", gitdir, tree)
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, base, "config", "--file", filepath.Join(gitdir, "config"), "core.worktree", "on")
	linked := filepath.Join(base, "wt")
	git(t, tree, "worktree", "add", "-q", "-b", "b2", linked)

	got, err := repo.Main(linked)

	require.NoError(t, err)
	assert.Equal(t, tree, got, "not %s, which a boolean reading of the value would make", filepath.Join(gitdir, "true"))
}

func TestMainOfACheckoutWhoseGitDirectoryNamesAnotherTreeIsThatTree(t *testing.T) {
	base := real(t, t.TempDir())
	checkout := filepath.Join(base, "m")
	tree := filepath.Join(base, "t")
	require.NoError(t, os.Mkdir(tree, 0o755))
	git(t, base, "init", "-q", "-b", "trunk", checkout)
	git(t, base, "config", "--file", filepath.Join(checkout, ".git", "config"), "core.worktree", tree)

	got, err := repo.Main(checkout)

	require.NoError(t, err)
	assert.Equal(t, tree, got)
}

func TestMainOfALinkedWorktreeReadsCoreWorktreeFromAnIncludedFile(t *testing.T) {
	base := real(t, t.TempDir())
	gitdir := filepath.Join(base, "g")
	tree := filepath.Join(base, "tree")
	git(t, base, "init", "-q", "-b", "trunk", "--separate-git-dir", gitdir, tree)
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, base, "config", "--file", filepath.Join(gitdir, "inc"), "core.worktree", tree)
	git(t, base, "config", "--file", filepath.Join(gitdir, "config"), "include.path", "inc")
	linked := filepath.Join(base, "wt")
	git(t, tree, "worktree", "add", "-q", "-b", "b2", linked)

	got, err := repo.Main(linked)

	require.NoError(t, err)
	assert.Equal(t, tree, got)
}

func TestCleanGitEnvStripsRepositoryLocalVarsAndKeepsGitConfigAndOthers(t *testing.T) {
	in := []string{
		"PATH=/usr/bin",
		"HOME=/home/user",
		"GIT_DIR=/some/repo/.git",
		"GIT_WORK_TREE=/some/repo",
		"GIT_INDEX_FILE=/some/repo/.git/index",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=safe.directory",
		"GIT_CONFIG_VALUE_0=*",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
	}

	got := repo.CleanGitEnv(in)

	assert.Contains(t, got, "PATH=/usr/bin")
	assert.Contains(t, got, "HOME=/home/user")
	assert.Contains(t, got, "GIT_CONFIG_COUNT=1")
	assert.Contains(t, got, "GIT_CONFIG_KEY_0=safe.directory")
	assert.Contains(t, got, "GIT_CONFIG_VALUE_0=*")
	assert.Contains(t, got, "GIT_CONFIG_GLOBAL=/dev/null")
	assert.Contains(t, got, "GIT_CONFIG_NOSYSTEM=1")
	assert.NotContains(t, got, "GIT_DIR=/some/repo/.git")
	assert.NotContains(t, got, "GIT_WORK_TREE=/some/repo")
	assert.NotContains(t, got, "GIT_INDEX_FILE=/some/repo/.git/index")
}
