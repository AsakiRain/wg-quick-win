//go:build !windows

package wireguard

import (
	"os"
	"os/exec"
)

func configureWgBinCommand(_ *exec.Cmd) {}

func interruptWgBinProcess(proc *os.Process) error {
	return proc.Signal(os.Interrupt)
}
