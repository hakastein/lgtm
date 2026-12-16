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

func TestCheckWorktreeRefusesATreeOnAnotherBranchNamingBoth(t *testing.T) {
	main := t.TempDir()
	git(t, main, "init", "-q", "-b", "trunk")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	tree := filepath.Join(t.TempDir(), "tree")
	git(t, main, "worktree", "add", "-q", "-b", "feature-x", tree)

	err := repo.CheckWorktree(tree, main, "task")

	require.Error(t, err)
	assert.ErrorContains(t, err, tree)
	assert.ErrorContains(t, err, "feature-x")
	assert.ErrorContains(t, err, "task")
	assert.Error(t, repo.CheckWorktree(main, main, "task"))
}

func TestCheckWorktreeRefusesADetachedHead(t *testing.T) {
	main := t.TempDir()
	git(t, main, "init", "-q", "-b", "trunk")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, main, "checkout", "-q", "--detach")

	err := repo.CheckWorktree(main, main, "trunk")

	require.Error(t, err)
	assert.ErrorContains(t, err, "detached")
}

func TestCheckWorktreeRefusesADirectoryWithoutItsOwnGitEvenInsideAnotherRepository(t *testing.T) {
	main := t.TempDir()
	git(t, main, "init", "-q", "-b", "trunk")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	inside := filepath.Join(main, ".lgtm", "worktrees", "24")
	require.NoError(t, os.MkdirAll(inside, 0o755))

	err := repo.CheckWorktree(inside, main, "trunk")

	require.Error(t, err)
	assert.ErrorContains(t, err, inside)
	assert.Error(t, repo.CheckWorktree(filepath.Join(main, "absent"), main, "trunk"))
}

func TestCheckWorktreeDoesNotTakeATagOfTheBranchsNameForTheBranch(t *testing.T) {
	main := t.TempDir()
	git(t, main, "init", "-q", "-b", "trunk")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, main, "tag", "release")
	git(t, main, "checkout", "-q", "-b", "other")

	assert.Error(t, repo.CheckWorktree(main, main, "release"))
	assert.NoError(t, repo.CheckWorktree(main, main, "other"))

	git(t, main, "checkout", "-q", "-b", "release")
	assert.NoError(t, repo.CheckWorktree(main, main, "release"), "the branch and the tag share the name")
}

func TestCheckWorktreeRefusesATreeOfAnotherRepositoryOnTheSameBranchNamingBoth(t *testing.T) {
	main := real(t, t.TempDir())
	git(t, main, "init", "-q", "-b", "trunk")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, main, "checkout", "-q", "-b", "task")
	other := real(t, t.TempDir())
	git(t, other, "init", "-q", "-b", "trunk")
	git(t, other, "commit", "-q", "--allow-empty", "-m", "init")
	otherTree := filepath.Join(real(t, t.TempDir()), "tree")
	git(t, other, "worktree", "add", "-q", "-b", "task", otherTree)

	err := repo.CheckWorktree(otherTree, main, "task")

	require.Error(t, err)
	assert.ErrorContains(t, err, otherTree)
	assert.ErrorContains(t, err, other, "the message names the repository the tree belongs to")
	assert.ErrorContains(t, err, main, "the message names the repository the run belongs to")

	alone := real(t, t.TempDir())
	git(t, alone, "init", "-q", "-b", "task")
	git(t, alone, "commit", "-q", "--allow-empty", "-m", "init")
	err = repo.CheckWorktree(alone, main, "task")
	require.Error(t, err)
	assert.ErrorContains(t, err, alone)
	assert.ErrorContains(t, err, main)
}

func TestCheckWorktreeRefusesATreeWhoseGitDirectoryIsSeparateEvenWhenItLiesInTheMainTree(t *testing.T) {
	main := real(t, t.TempDir())
	git(t, main, "init", "-q", "-b", "trunk")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	tree := filepath.Join(real(t, t.TempDir()), "tree")
	git(t, main, "init", "-q", "-b", "task", "--separate-git-dir", filepath.Join(main, "other.git"), tree)
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "init")

	err := repo.CheckWorktree(tree, main, "task")

	require.Error(t, err)
	assert.ErrorContains(t, err, tree)
	assert.ErrorContains(t, err, main)
	assert.ErrorContains(t, err, filepath.Join(main, "other.git"), "the message names the repository the tree belongs to")
}

func TestCheckWorktreeAcceptsASymlinkToTheRunsMainTree(t *testing.T) {
	main := real(t, t.TempDir())
	git(t, main, "init", "-q", "-b", "trunk")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(main, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}

	assert.NoError(t, repo.CheckWorktree(link, main, "trunk"))
}

func TestCheckWorktreeAcceptsTheMainTreeAndALinkedWorktreeOfTheRunsRepository(t *testing.T) {
	main := t.TempDir()
	git(t, main, "init", "-q", "-b", "trunk")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	tree := filepath.Join(t.TempDir(), "tree")
	git(t, main, "worktree", "add", "-q", "-b", "task", tree)

	assert.NoError(t, repo.CheckWorktree(main, main, "trunk"), "worktree: . is the main tree itself")
	assert.NoError(t, repo.CheckWorktree(tree, main, "task"))
	assert.NoError(t, repo.CheckWorktree(tree, real(t, main), "task"), "the run's main tree may be spelled with its links resolved")
}

func commitedRepository(t *testing.T) string {
	t.Helper()
	dir := real(t, t.TempDir())
	git(t, dir, "init", "-q", "-b", "trunk")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	return dir
}

func submodule(t *testing.T) string {
	t.Helper()
	super := commitedRepository(t)
	source := commitedRepository(t)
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
	source := commitedRepository(t)
	bare := filepath.Join(real(t, t.TempDir()), "bare.git")
	git(t, source, "clone", "-q", "--bare", source, bare)
	tree := filepath.Join(real(t, t.TempDir()), "tree")
	git(t, bare, "worktree", "add", "-q", "-b", "task", tree)

	got, err := repo.Main(tree)

	assert.Empty(t, got)
	assert.ErrorContains(t, err, "no main working tree")
}

func TestMainOfABareRepositoryNamedDotGitIsTheParentFromItsWorktreeAndFromItsParent(t *testing.T) {
	source := commitedRepository(t)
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
	source := commitedRepository(t)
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
	assert.NoError(t, repo.CheckWorktree(feat, proj, "feat"))
	err = repo.CheckWorktree(proj, proj, "feat")
	require.Error(t, err, "the entry directory is not a working tree")
	assert.ErrorContains(t, err, "no working tree at")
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

func TestCheckWorktreeAndHeadAnswerForTheDirectoryWhateverGitDirIsExported(t *testing.T) {
	main := real(t, t.TempDir())
	git(t, main, "init", "-q", "-b", "main")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")
	linked := filepath.Join(real(t, t.TempDir()), "linked")
	git(t, main, "worktree", "add", "-q", "-b", "b2", linked)
	git(t, linked, "commit", "-q", "--allow-empty", "-m", "work")
	want := git(t, linked, "rev-parse", "HEAD")
	require.NotEqual(t, git(t, main, "rev-parse", "HEAD"), want)
	// After the fixtures: the git helper above would obey the variable too.
	t.Setenv("GIT_DIR", filepath.Join(main, ".git"))

	assert.NoError(t, repo.CheckWorktree(linked, main, "b2"))
	err := repo.CheckWorktree(linked, main, "main")
	assert.ErrorContains(t, err, "b2")
	head, err := repo.Head(linked)
	require.NoError(t, err)
	assert.Equal(t, want, head)
}

func TestCheckWorktreeRefusesAnEmptyGitInsideTheMainTreeAsNotItsOwnTree(t *testing.T) {
	main := real(t, t.TempDir())
	git(t, main, "init", "-q", "-b", "main")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "init")

	asDirectory := filepath.Join(main, "dir")
	require.NoError(t, os.MkdirAll(filepath.Join(asDirectory, ".git"), 0o755))
	asFile := filepath.Join(main, "file")
	require.NoError(t, os.Mkdir(asFile, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(asFile, ".git"), nil, 0o644))

	for _, dir := range []string{asDirectory, asFile} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			err := repo.CheckWorktree(dir, main, "main")

			require.Error(t, err)
			assert.ErrorContains(t, err, "no working tree at "+dir)
		})
	}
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

func TestCheckWorktreeKeepsGitsConfigurationVariables(t *testing.T) {
	tree := real(t, t.TempDir())
	git(t, tree, "init", "-q", "-b", "main")
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "init")
	require.NoError(t, repo.CheckWorktree(tree, tree, "main"))
	// After the fixtures: the git helper above would obey the variables too.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.bare")
	t.Setenv("GIT_CONFIG_VALUE_0", "maybe")

	err := repo.CheckWorktree(tree, tree, "main")

	require.Error(t, err)
	assert.ErrorContains(t, err, "bad boolean config value")
}
