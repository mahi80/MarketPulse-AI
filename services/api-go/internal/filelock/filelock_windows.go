//go:build windows

package filelock

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	errorLockViolation      = syscall.Errno(33)
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = kernel32.NewProc("LockFileEx")
	procUnlockFileEx = kernel32.NewProc("UnlockFileEx")
)

// lockFile takes a non-blocking exclusive byte-range lock through LockFileEx so
// the operating system releases it automatically when the process exits or
// crashes, avoiding a stale marker that would require manual cleanup.
func lockFile(f *os.File) error {
	var ov syscall.Overlapped
	r1, _, e1 := procLockFileEx.Call(
		f.Fd(),
		uintptr(lockfileExclusiveLock|lockfileFailImmediately),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ov)),
	)
	if r1 == 0 {
		if errno, ok := e1.(syscall.Errno); ok && errno == errorLockViolation {
			return ErrLocked
		}
		return fmt.Errorf("filelock: LockFileEx: %w", e1)
	}
	return nil
}

func unlockFile(f *os.File) error {
	var ov syscall.Overlapped
	r1, _, e1 := procUnlockFileEx.Call(
		f.Fd(),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ov)),
	)
	if r1 == 0 {
		return fmt.Errorf("filelock: UnlockFileEx: %w", e1)
	}
	return nil
}
