//go:build windows

package retry

import (
	"errors"
	"syscall"
)

func isTransient(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == syscall.ERROR_ACCESS_DENIED || errno == syscall.ERROR_SHARING_VIOLATION
}
