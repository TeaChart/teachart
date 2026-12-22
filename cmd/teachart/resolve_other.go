//go:build !windows

package cmd

import "path/filepath"

func resolvePath(name string) (string, error) {
	return filepath.EvalSymlinks(name)
}
