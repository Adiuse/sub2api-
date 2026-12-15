//go:build !windows

package chatgptbrowseragent

import (
	"os"
	"path/filepath"
)

func credentialBytes(data []byte, _ bool) ([]byte, error) { return data, nil }
func privateMode(m os.FileMode) bool                      { return m.Perm()&0077 == 0 }

// Persist the directory entry as well as the already-synced file contents.
func replaceCredentialFile(temp, path string) error {
	if err := os.Rename(temp, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
}
