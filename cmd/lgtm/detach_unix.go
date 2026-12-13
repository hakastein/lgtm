//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// The ingest outlives the hook: the harness signals the hook's session, not this one.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
