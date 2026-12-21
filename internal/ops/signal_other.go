//go:build !unix

package ops

import "errors"

func terminateForUpdate() error {
	return errors.New("in-place upgrade restart is unavailable on this platform")
}
