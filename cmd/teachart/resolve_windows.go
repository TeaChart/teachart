package cmd

import (
	"os"

	"golang.org/x/sys/windows"
)

// resolvePath also resolves junctions and substituted drives, which filepath.EvalSymlinks does not follow.
func resolvePath(name string) (string, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(path, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", &os.PathError{Op: "open", Path: name, Err: err}
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	const volumeNameGUID = 1
	// Volumes without a drive letter have only a GUID name.
	for _, flags := range []uint32{0, volumeNameGUID} {
		buffer := make([]uint16, windows.MAX_LONG_PATH)
		var n uint32
		n, err = windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), flags)
		if err == nil && n < uint32(len(buffer)) {
			return windows.UTF16ToString(buffer[:n]), nil
		}
	}
	return "", &os.PathError{Op: "resolve", Path: name, Err: err}
}
