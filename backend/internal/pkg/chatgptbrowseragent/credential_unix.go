//go:build !windows

package chatgptbrowseragent

import "os"

func credentialBytes(data []byte, _ bool) ([]byte, error) { return data, nil }
func privateMode(m os.FileMode) bool                      { return m.Perm()&0077 == 0 }
