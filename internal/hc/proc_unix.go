//go:build unix

package hc

import (
	"os/exec"
	"syscall"
)

// ownGroup keeps a terminal's Ctrl-C, which goes to the whole foreground group, away from hc connect, so
// baton can still release its claims. hc connect still ends when baton does, because its stdin closes.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
