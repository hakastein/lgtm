package main

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// The child gets a console without a window, and the console programs it starts, such as git, inherit that console instead of opening their own windows.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
}
