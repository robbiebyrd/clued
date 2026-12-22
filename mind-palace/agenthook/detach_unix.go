// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (detach_unix.go), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

//go:build !windows

package agenthook

import "syscall"

// detachSysProcAttr severs the child from the parent's session so it survives
// the parent's exit and any process-group signals from the agent.
func detachSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
