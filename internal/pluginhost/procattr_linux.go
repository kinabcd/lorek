package pluginhost

import (
	"os/exec"
	"syscall"
)

// setProcAttr kills the plugin when Lorek dies without stopping it.
func setProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
