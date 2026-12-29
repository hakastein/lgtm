package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// standInAgy puts the program of testdata/agy first in PATH, so that no test starts the real one.
func standInAgy(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	out, err := exec.Command("go", "build", "-o", bin, "./testdata/agy").CombinedOutput()
	require.NoError(t, err, string(out))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCheckFailsOnAnEffortTheHarnessOfTheSessionRefuses(t *testing.T) {
	standInAgy(t)
	w := workspace(t, "", "models:\n  default: [{model: gemini-4-neon, effort: high}]\n  reviewer: [{model: gemini-4-neon, effort: xhigh}]\n")
	writeWorkflow(t, w.repo, "performers", performersWorkflow)

	out, err := w.runAs("antigravity", w.repo, "check")

	require.Error(t, err, out)
	var failed []string
	for line := range strings.Lines(out) {
		if strings.HasPrefix(line, "FAIL") {
			failed = append(failed, line)
		}
	}
	require.Len(t, failed, 1, out)
	for _, part := range []string{"antigravity", "gemini-4-neon", "xhigh", "performers.work.reviewer"} {
		assert.Contains(t, failed[0], part)
	}
}
