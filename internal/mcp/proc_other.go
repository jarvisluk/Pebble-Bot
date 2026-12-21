//go:build !unix

package mcp

import "os/exec"

func configureUpstreamProcessGroup(*exec.Cmd) {}

func killUpstreamProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
