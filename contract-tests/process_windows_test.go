//go:build windows

package contract

// Starting and stopping the server under test on Windows.

import (
	"fmt"
	"os/exec"
)

func exeSuffix() string { return ".exe" }

func ownGroup(cmd *exec.Cmd) {}

// taskkill /T ends the server and everything it started.
func stopGroup(cmd *exec.Cmd) {
	_ = exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(cmd.Process.Pid)).Run()
}
