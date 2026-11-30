//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Tests replace this function to count full-file reads.
var hashExecutableFile = hashFileContents

// executableIdentity changes when a file is replaced or written. changeTime
// also moves when a writer restores the size and last write time.
type executableIdentity struct {
	volume     uint32
	fileIndex  uint64
	size       uint64
	lastWrite  int64
	changeTime int64
}

// fileBasicInfo matches the Windows FILE_BASIC_INFO layout.
type fileBasicInfo struct {
	CreationTime   int64
	LastAccessTime int64
	LastWriteTime  int64
	ChangeTime     int64
	FileAttributes uint32
	_              uint32
}

// Ownership checks normally concern one executable, so one entry is enough.
// The lock also makes concurrent checks share a single read.
var executableHashCache struct {
	sync.Mutex
	path     string
	identity executableIdentity
	hash     string
}

func resetExecutableHashCache() {
	executableHashCache.Lock()
	defer executableHashCache.Unlock()
	executableHashCache.path = ""
	executableHashCache.identity = executableIdentity{}
	executableHashCache.hash = ""
}

func readExecutableIdentity(file *os.File) (executableIdentity, error) {
	handle := windows.Handle(file.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return executableIdentity{}, err
	}
	var basic fileBasicInfo
	if err := windows.GetFileInformationByHandleEx(
		handle, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic)),
	); err != nil {
		return executableIdentity{}, err
	}
	return executableIdentity{
		volume:     info.VolumeSerialNumber,
		fileIndex:  uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
		size:       uint64(info.FileSizeHigh)<<32 | uint64(info.FileSizeLow),
		lastWrite:  basic.LastWriteTime,
		changeTime: basic.ChangeTime,
	}, nil
}

// cachedExecutableHash returns the hash of the whole file, but rereads it only
// when the file identity changes. Failed reads, and files that change while
// being read, are never cached. Use executableMatchesNow before terminating a
// process.
func cachedExecutableHash(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	key := strings.ToLower(filepath.Clean(path))

	executableHashCache.Lock()
	defer executableHashCache.Unlock()
	before, err := readExecutableIdentity(file)
	if err != nil {
		// Without an identity there is no safe way to reuse a hash.
		return hashExecutableFile(file)
	}
	if executableHashCache.hash != "" && executableHashCache.path == key && executableHashCache.identity == before {
		return executableHashCache.hash
	}
	hash := hashExecutableFile(file)
	if hash == "" {
		return ""
	}
	if after, err := readExecutableIdentity(file); err == nil && after == before {
		executableHashCache.path = key
		executableHashCache.identity = before
		executableHashCache.hash = hash
	}
	return hash
}

// executableMatchesNow rereads the executable instead of trusting the cache.
func executableMatchesNow(state sharedServerState) bool {
	return state.ExecutableHash != "" && state.ExecutableHash == executableHash(state.Executable)
}
