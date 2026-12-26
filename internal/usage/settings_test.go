package usage_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/usage"
)

func repository(t *testing.T, repoYAML, localYAML string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.yaml"), []byte("prices: prices.json\n"+repoYAML), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.local.yaml"), []byte(localYAML), 0o644))
	return dir
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, repo.CleanGitEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

func TestSettingsAllowProgramsOnlyFromALocalFileGitDoesNotTrack(t *testing.T) {
	dir := repository(t, "", "allowed-programs: [git]\n")

	s, err := usage.Settings(dir)
	require.NoError(t, err)
	assert.Equal(t, []string{"git"}, s.AllowedPrograms)

	git(t, dir, "add", "lgtm.local.yaml")
	_, err = usage.Settings(dir)
	assert.ErrorContains(t, err, "allowed-programs")

	git(t, dir, "rm", "--cached", "-q", "lgtm.local.yaml")
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("corrupt"), 0o644))
	_, err = usage.Settings(dir)
	assert.ErrorContains(t, err, "allowed-programs", "git that cannot answer is not trusted")
}

func TestSettingsRefuseAHarnessWithoutADriver(t *testing.T) {
	_, err := usage.Settings(repository(t, "harnesses:\n  qa: one\nhooks: [two]\nlimits:\n  three: {seven_day: 80}\n", ""))
	for _, name := range []string{"harnesses.qa: one", "hooks: two", "limits: three"} {
		assert.ErrorContains(t, err, name)
	}
}
