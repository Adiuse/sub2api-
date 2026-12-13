//go:build !linux

package chatgptbrowseragent

import (
	"errors"
	"os"
)

func acquireProfileLock(string) (*os.File, error) {
	return nil, errors.New("ChatGPT Browser Agent profile locking currently supports Linux only")
}

func releaseProfileLock(file *os.File) error {
	if file == nil {
		return nil
	}
	return file.Close()
}
