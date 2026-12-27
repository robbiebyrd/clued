package planreview

import "os/exec"

// detach does nothing: the tests that need it run on Unix only.
func detach(*exec.Cmd) {}
