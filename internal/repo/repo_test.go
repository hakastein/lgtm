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

func TestMainOfALinkedWorktreeIsTheMainTree(t *testing.T) {
	main := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = main
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	git("init", "-q")
	git("-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init")
	tree := filepath.Join(main, ".lgtm", "worktrees", "T-1")
	git("worktree", "add", "-q", tree)
	sub := filepath.Join(tree, "pkg")
	require.NoError(t, os.MkdirAll(sub, 0o755))

	got, err := repo.Main(sub)
	require.NoError(t, err)
	want, _ := filepath.EvalSymlinks(main)
	got, _ = filepath.EvalSymlinks(got)
	assert.Equal(t, want, got)

	root, err := repo.Root(sub)
	require.NoError(t, err)
	assert.Equal(t, tree, root)
}
