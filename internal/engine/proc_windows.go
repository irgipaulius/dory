//go:build windows

package engine

import "os/exec"

func detach(cmd *exec.Cmd) {}

func stop(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
