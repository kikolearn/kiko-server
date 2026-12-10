//go:build !windows

package contract

// Starting and stopping the server under test on Mac and Linux (and in CI). The "//go:build" line
// above picks this file or process_windows_test.go, like a Maven profile per operating system.

import (
	"os/exec"
	"syscall"
)

func exeSuffix() string { return "" }

func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func stopGroup(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
