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
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = main
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	run("init", "-q")
	run("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init")
	tree := filepath.Join(main, ".lgtm", "worktrees", "T-1")
	run("worktree", "add", "-q", tree)
	sub := filepath.Join(tree, "pkg")
	require.NoError(t, os.MkdirAll(sub, 0o755))

	got, err := repo.Main(sub)
	require.NoError(t, err)
	assert.Equal(t, real(t, main), real(t, got))

	root, git := repo.Root(sub)
	assert.True(t, git)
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
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimRight(string(out), "\r\n")
}

func TestHeadIsTheFullCommitOfTheWorkingTreeItIsAskedAbout(t *testing.T) {
	main := t.TempDir()
	git(t, main, "init", "-q")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	tree := filepath.Join(t.TempDir(), "tree")
	git(t, main, "worktree", "add", "-q", "-b", "task", tree)
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "work")

	inMain, err := repo.Head(main)
	require.NoError(t, err)
	inTree, err := repo.Head(tree)
	require.NoError(t, err)

	assert.Equal(t, git(t, main, "rev-parse", "HEAD"), inMain)
	assert.Equal(t, git(t, tree, "rev-parse", "HEAD"), inTree)
	assert.Len(t, inTree, len(inMain))
	assert.NotEqual(t, inMain, inTree, "each working tree answers for its own branch")
}

func TestHeadOutsideARepositoryIsAnErrorWithGitsMessage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	t.Setenv("LC_ALL", "C")

	commit, err := repo.Head(dir)

	assert.Empty(t, commit)
	assert.ErrorContains(t, err, "not a git repository")
}

func TestHeadOfARepositoryWithoutCommitsIsAnError(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")

	commit, err := repo.Head(dir)

	assert.Empty(t, commit)
	assert.Error(t, err)
}
