//go:build unix

package main

import (
	"context"
	"os/exec"
	"syscall"
)

const shellName = "sh -c"

func shellCommand(ctx context.Context, line string) *exec.Cmd {
	return exec.CommandContext(ctx, "sh", "-c", line)
}

// npm, npx and the shell start the suite as a child of their own, which
// stopping the started process alone would leave running.
func stopGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
