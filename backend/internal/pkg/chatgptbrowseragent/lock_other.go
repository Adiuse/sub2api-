//go:build !linux && !darwin && !windows

package chatgptbrowseragent

import (
	"errors"
	"os"
)

func acquireProfileLock(string) (*os.File, error) {
	return nil, errors.New("ChatGPT Browser Agent profile locking is unsupported on this platform")
}

func releaseProfileLock(file *os.File) error {
	if file == nil {
		return nil
	}
	return file.Close()
}
