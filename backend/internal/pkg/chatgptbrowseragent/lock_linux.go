//go:build linux

package chatgptbrowseragent

import (
	"fmt"
	"os"
	"syscall"
)

func acquireProfileLock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open browser profile lock: %w", err)
	}
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("secure browser profile lock: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("browser profile is already managed by another Browser Agent: %w", err)
	}
	return file, nil
}

func releaseProfileLock(file *os.File) error {
	if file == nil {
		return nil
	}
	unlockErr := syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	closeErr := file.Close()
	if unlockErr != nil {
		return fmt.Errorf("unlock browser profile: %w", unlockErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close browser profile lock: %w", closeErr)
	}
	return nil
}
