package repo_test

import (
	"os"
	"os/exec"
	"path/filepath"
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
