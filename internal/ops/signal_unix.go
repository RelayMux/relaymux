//go:build unix

package ops

import (
	"os"
	"syscall"
)

func terminateForUpdate() error {
	return syscall.Kill(os.Getpid(), syscall.SIGTERM)
}
