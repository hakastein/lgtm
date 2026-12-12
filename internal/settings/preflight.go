package settings

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// pipelineSkill is the skill whose directory holds the built-in role files.
const pipelineSkill = "lgtm"

// Preflight lists the requirements of the pipeline that are not met: role files,
// skills and the programs of command roles. Tool checks are run separately.
func (s *Settings) Preflight(repo string) []string {
	var failures []string
	add := func(format string, args ...any) { failures = append(failures, fmt.Sprintf(format, args...)) }

	dirs := make([]string, 0, len(s.SkillDirs))
	for _, dir := range s.SkillDirs {
		dir = ExpandHome(dir)
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(repo, dir)
		}
		if !isDir(dir) {
			add("skill-dirs: %s is not a directory", dir)
			continue
		}
		dirs = append(dirs, dir)
	}
	if len(s.SkillDirs) == 0 {
		add("skill-dirs is empty: role files and skills cannot be found")
	}
	inSkillDirs := func(rel string) bool {
		for _, dir := range dirs {
			if isFile(filepath.Join(dir, rel)) {
				return true
			}
		}
		return false
	}

	for name, role := range s.Roles {
		if role.Command != "" {
			program := strings.Fields(role.Command)[0]
			if _, err := exec.LookPath(program); err != nil {
				add("roles.%s: command %s is not on PATH", name, program)
			}
		}
		if role.File != "" && !isFile(filepath.Join(repo, role.File)) && !inSkillDirs(filepath.Join(pipelineSkill, role.File)) {
			add("roles.%s: file %s is neither in the repository nor in %s of a skill directory", name, role.File, pipelineSkill)
		}
		if role.File == "" && role.Command == "" && role.Assignment == "" && len(role.Skills) == 0 {
			add("roles.%s has nothing to work from: give it a file, an assignment or skills", name)
		}
		for _, skill := range role.Skills {
			if !inSkillDirs(filepath.Join(skill, "SKILL.md")) {
				add("roles.%s: skill %s is in no skill directory", name, skill)
			}
		}
	}
	for _, skill := range s.Orchestrator.Skills {
		if !inSkillDirs(filepath.Join(skill, "SKILL.md")) {
			add("orchestrator: skill %s is in no skill directory", skill)
		}
	}
	for name, tool := range s.Tools {
		if tool.Skill != "" && !inSkillDirs(filepath.Join(tool.Skill, "SKILL.md")) {
			add("tools.%s: skill %s is in no skill directory", name, tool.Skill)
		}
	}
	sort.Strings(failures)
	return failures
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
