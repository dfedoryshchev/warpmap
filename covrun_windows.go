package main

import (
	"context"
	"os"
	"os/exec"
	"syscall"
)

const shellName = "cmd /c"

func shellCommand(ctx context.Context, line string) *exec.Cmd {
	sh := os.Getenv("ComSpec")
	if sh == "" {
		sh = "cmd.exe"
	}
	cmd := exec.CommandContext(ctx, sh)
	// cmd.exe does not unquote its command line the way Go quotes arguments,
	// so a line holding quotes would reach it mangled; it is passed as written.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + sh + `" /d /s /c "` + line + `"`}
	return cmd
}

func stopGroup(*exec.Cmd) {}
