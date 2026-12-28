package process

import (
	"os/exec"
	"runtime"
	"testing"
)

func TestHideWindowNil(t *testing.T) {
	HideWindow(nil)
}

func TestHideWindowNonWindowsNoop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("non-Windows behavior")
	}
	cmd := exec.Command("echo", "hi")
	if cmd.SysProcAttr != nil {
		t.Fatal("expected nil SysProcAttr before HideWindow")
	}
	HideWindow(cmd)
	if cmd.SysProcAttr != nil {
		t.Fatal("expected SysProcAttr to remain nil on non-Windows")
	}
}
