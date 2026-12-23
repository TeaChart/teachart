// Copyright © 2026 TeaChart Authors

package repo

import "os"

// Access rights cannot be read from the file mode on Windows.
func dirWritable(path string) error {
	dir, err := os.MkdirTemp(path, ".teachart-*")
	if err != nil {
		return err
	}
	return os.Remove(dir)
}
