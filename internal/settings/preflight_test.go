package settings_test

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/settings"
)

func TestPreflightIsEmptyWhenSkillDirsAndSoulAreInPlace(t *testing.T) {
	personalDir, repo := dirs(t)
	skills := t.TempDir()
	write(t, filepath.Join(skills, "lgtm", "SOUL.md"), "soul")
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+
		"skill-dirs: ["+strconv.Quote(skills)+"]\nsoul: SOUL.md\n")
	s, err := settings.Load(personalDir, repo)
	require.NoError(t, err)

	assert.Empty(t, s.Preflight(repo))
}

func TestPreflightPassesWithoutASoul(t *testing.T) {
	personalDir, repo := dirs(t)
	skills := t.TempDir()
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+
		"skill-dirs: ["+strconv.Quote(skills)+"]\n")
	s, err := settings.Load(personalDir, repo)
	require.NoError(t, err)

	assert.Empty(t, s.Soul)
	assert.Empty(t, s.Preflight(repo))
}

func TestPreflightReportsMissingSkillDirAndMissingSoul(t *testing.T) {
	personalDir, repo := dirs(t)
	skills := t.TempDir()
	missing := filepath.Join(skills, "no", "such", "dir")
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+
		"skill-dirs: ["+strconv.Quote(skills)+", "+strconv.Quote(missing)+"]\nsoul: docs/soul.md\n")
	s, err := settings.Load(personalDir, repo)
	require.NoError(t, err)

	failures := s.Preflight(repo)
	require.Len(t, failures, 2)
	assert.Contains(t, failures[0], "skill-dirs: "+missing+" is not a directory")
	assert.Contains(t, failures[1], "soul docs/soul.md is not found")
}

func TestPreflightAsksForSkillDirs(t *testing.T) {
	personalDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalSettings)
	s, err := settings.Load(personalDir, repo)
	require.NoError(t, err)

	assert.NotEmpty(t, s.Preflight(repo))
	assert.Contains(t, s.Preflight(repo)[0], "skill-dirs")
}

func TestFileFindsPersonalRepositoryAndPipelineFiles(t *testing.T) {
	personalDir, repo := dirs(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	skills := t.TempDir()
	write(t, filepath.Join(home, "roles", "personal.md"), "role")
	write(t, filepath.Join(repo, "docs", "team.md"), "role")
	write(t, filepath.Join(skills, "lgtm", "qa.md"), "role")
	write(t, filepath.Join(skills, "lgtm", "both.md"), "role")
	write(t, filepath.Join(repo, "both.md"), "role")
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+
		"skill-dirs: ["+strconv.Quote(skills)+"]\n")
	s, err := settings.Load(personalDir, repo)
	require.NoError(t, err)

	for file, want := range map[string]string{
		"~/roles/personal.md":                       filepath.Join(home, "roles", "personal.md"),
		filepath.Join(home, "roles", "personal.md"): filepath.Join(home, "roles", "personal.md"),
		"docs/team.md":                              filepath.Join(repo, "docs", "team.md"),
		"qa.md":                                     filepath.Join(skills, "lgtm", "qa.md"),
		"both.md":                                   filepath.Join(repo, "both.md"),
	} {
		path, ok := s.File(repo, file)
		assert.True(t, ok, file)
		assert.Equal(t, want, path, file)
	}
	_, ok := s.File(repo, "~/roles/missing.md")
	assert.False(t, ok)
}
