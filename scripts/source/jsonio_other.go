//go:build !windows

package main

import "os"

func replaceJSONFile(source, destination string) error {
	return os.Rename(source, destination)
}
