package repo

import "path/filepath"

// canonical gives a Windows path the case of the file system and an upper-case drive letter: a shell, a harness
// and git spell one directory differently, and the run is found by the spelling.
func canonical(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}
