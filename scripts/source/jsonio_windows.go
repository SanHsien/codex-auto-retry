package main

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func replaceJSONFile(source, destination string) error {
	from, err := jsonReplacePath(source)
	if err != nil {
		return err
	}
	to, err := jsonReplacePath(destination)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func jsonReplacePath(path string) (*uint16, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// Preserve long-path support previously provided by os.Rename.
	if len(full) >= 248 && !strings.HasPrefix(full, `\\?\`) && !strings.HasPrefix(full, `\\.\`) {
		if strings.HasPrefix(full, `\\`) {
			full = `\\?\UNC\` + full[2:]
		} else {
			full = `\\?\` + full
		}
	}
	return windows.UTF16PtrFromString(full)
}
