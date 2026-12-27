package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// pipelineSkill is the skill in whose directory File looks up a bare file name of a role, a step or the soul.
const pipelineSkill = "lgtm"

// Preflight lists environment requirements of settings that are not met: skill-dirs and orchestrator soul.
func (s *Settings) Preflight(repo string) []string {
	var failures []string
	add := func(format string, args ...any) { failures = append(failures, fmt.Sprintf(format, args...)) }

	for _, dir := range s.skillDirs(repo) {
		if !isDir(dir) {
			add("skill-dirs: %s is not a directory", dir)
		}
	}
	if len(s.SkillDirs) == 0 {
		add("skill-dirs is empty: role files and skills cannot be found")
	}
	if _, ok := s.File(repo, s.Soul); s.Soul != "" && !ok {
		add("soul %s is not found: an absolute or ~ path, a path in the repository, or a file of %s in a skill directory", s.Soul, pipelineSkill)
	}
	sort.Strings(failures)
	return failures
}

// SkillExists reports whether the skill named by entry (e.g. "ponytail" or "ponytail ultra") exists in any skill-dir.
func (s *Settings) SkillExists(repo, entry string) bool {
	name0 := skillName(entry)
	if name0 == "" {
		return false
	}
	_, ok := s.inSkillDirs(repo, filepath.Join(name0, "SKILL.md"))
	return ok
}

// OrchestratorSkill finds the skill the orchestrator of a run works by.
func (s *Settings) OrchestratorSkill(repo string) (string, bool) {
	return s.inSkillDirs(repo, filepath.Join(pipelineSkill, "SKILL.md"))
}

// File finds a file the settings name: an absolute or ~ path, a path in the repository, or a file of the pipeline
// skill in a skill directory. It returns the path found, or file itself and false.
func (s *Settings) File(repo, file string) (string, bool) {
	if path := ExpandHome(file); filepath.IsAbs(path) {
		return path, isFile(path)
	}
	if path := filepath.Join(repo, file); isFile(path) {
		return path, true
	}
	if path, ok := s.inSkillDirs(repo, filepath.Join(pipelineSkill, file)); ok {
		return path, true
	}
	return file, false
}

func (s *Settings) skillDirs(repo string) []string {
	dirs := make([]string, 0, len(s.SkillDirs))
	for _, dir := range s.SkillDirs {
		dir = ExpandHome(dir)
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(repo, dir)
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

func (s *Settings) inSkillDirs(repo, rel string) (string, bool) {
	for _, dir := range s.skillDirs(repo) {
		if path := filepath.Join(dir, rel); isFile(path) {
			return path, true
		}
	}
	return "", false
}

// skillName returns the skill's directory name from an entry such as "ponytail" or "ponytail ultra".
func skillName(entry string) string {
	fields := strings.Fields(entry)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func ExpandHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
