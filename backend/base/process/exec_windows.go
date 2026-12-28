//go:build windows

package process

import (
	"os/exec"
	"syscall"
)

// HideWindow prevents a console child process from flashing a black window
// when launched from the GUI application. Existing creation flags and
// attributes on cmd are preserved.
func HideWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= CREATE_NO_WINDOW
}
