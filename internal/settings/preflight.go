package settings

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// pipelineSkill is the skill in whose directory File looks up a bare file name of a role, a step or the soul.
const pipelineSkill = "lgtm"

// Preflight lists the requirements of the pipeline that are not met: role files,
// skills and the programs of command roles. Tool checks are run separately.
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
	inSkillDirs := func(rel string) bool {
		_, ok := s.inSkillDirs(repo, rel)
		return ok
	}

	for name, role := range s.Roles {
		if role.Command != "" {
			program := strings.Fields(role.Command)[0]
			if _, err := exec.LookPath(program); err != nil {
				add("roles.%s: command %s is not on PATH", name, program)
			}
		}
		if _, ok := s.File(repo, role.File); role.File != "" && !ok {
			add("roles.%s: file %s is not found: an absolute or ~ path, a path in the repository, or a file of %s in a skill directory", name, role.File, pipelineSkill)
		}
		if role.File == "" && role.Command == "" && role.Assignment == "" && len(role.Skills) == 0 {
			add("roles.%s has nothing to work from: give it a file, an assignment or skills", name)
		}
		for _, skill := range role.Skills {
			name0 := skillName(skill)
			if name0 == "" || !inSkillDirs(filepath.Join(name0, "SKILL.md")) {
				add("roles.%s: skill %s is in no skill directory", name, skill)
			}
		}
	}
	for _, step := range s.Pipeline.Order() {
		state, _ := s.Pipeline.State(step)
		if _, ok := s.File(repo, state.Meta.File); state.Meta.File != "" && !ok {
			add("pipeline.%s: file %s is not found: an absolute or ~ path, a path in the repository, or a file of %s in a skill directory", step, state.Meta.File, pipelineSkill)
		}
	}
	if _, ok := s.File(repo, s.Orchestrator.Soul); s.Orchestrator.Soul != "" && !ok {
		add("orchestrator: soul %s is not found: an absolute or ~ path, a path in the repository, or a file of %s in a skill directory", s.Orchestrator.Soul, pipelineSkill)
	}
	for _, skill := range s.Orchestrator.Skills {
		name0 := skillName(skill)
		if name0 == "" || !inSkillDirs(filepath.Join(name0, "SKILL.md")) {
			add("orchestrator: skill %s is in no skill directory", skill)
		}
	}
	for name, tool := range s.Tools {
		if tool.Skill != "" {
			name0 := skillName(tool.Skill)
			if name0 == "" || !inSkillDirs(filepath.Join(name0, "SKILL.md")) {
				add("tools.%s: skill %s is in no skill directory", name, tool.Skill)
			}
		}
	}
	sort.Strings(failures)
	return failures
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
