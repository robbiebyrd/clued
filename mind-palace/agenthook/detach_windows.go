// Adapted from github.com/speakeasy-api/agenthooks v0.7.7 (detach_windows.go), Copyright (c) 2026 Speakeasy, MIT licence; see LICENSE.agenthooks.

//go:build windows

package agenthook

import "syscall"

const (
	createNewProcessGroup = 0x00000200
	detachedProcess       = 0x00000008
)

// detachSysProcAttr severs the child from the parent's console and process
// group so it survives the parent's exit and any ctrl-event broadcasts from
// the agent.
func detachSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: createNewProcessGroup | detachedProcess}
}
