//go:build !windows

package sshrunner

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
