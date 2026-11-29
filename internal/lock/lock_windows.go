//go:build windows

package lock

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

func tryLock(f *os.File) (bool, error) {
	const lockfileExclusiveLock = 0x00000002
	const lockfileFailImmediately = 0x00000001
	const errorLockViolation syscall.Errno = 33
	overlapped := syscall.Overlapped{OffsetHigh: 1}
	r, _, err := lockFileEx.Call(
		f.Fd(),
		lockfileExclusiveLock|lockfileFailImmediately,
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&overlapped)),
	)
	runtime.KeepAlive(f)
	if r != 0 {
		return true, nil
	}
	if err == errorLockViolation {
		return false, nil
	}
	return false, err
}
