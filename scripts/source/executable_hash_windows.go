//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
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

// Account preparation obeys its caller's deadline even when another caller
// holds the cache lock. The recovery and termination readers are unchanged.
func accountExecutableHash(ctx context.Context, path string, fresh bool) string {
	if ctx.Err() != nil {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	if !fresh {
		wait := time.NewTicker(10 * time.Millisecond)
		defer wait.Stop()
		for !executableHashCache.TryLock() {
			select {
			case <-ctx.Done():
				return ""
			case <-wait.C:
			}
		}
		defer executableHashCache.Unlock()
	}
	before, err := readExecutableIdentity(file)
	if err != nil || ctx.Err() != nil {
		return ""
	}
	key := strings.ToLower(filepath.Clean(path))
	if !fresh && executableHashCache.path == key && executableHashCache.identity == before && executableHashCache.hash != "" {
		return executableHashCache.hash
	}
	stop := context.AfterFunc(ctx, func() { _ = file.Close() })
	defer stop()
	hash := hashAccountExecutableFile(ctx, file)
	after, err := readExecutableIdentity(file)
	if hash == "" || err != nil || after != before || ctx.Err() != nil {
		return ""
	}
	if !fresh {
		executableHashCache.path, executableHashCache.identity, executableHashCache.hash = key, before, hash
	}
	return hash
}

var hashAccountExecutableFile = func(ctx context.Context, file *os.File) string {
	hash := sha256.New()
	if _, err := io.Copy(hash, accountHashReader{ctx, file}); err != nil {
		return ""
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

type accountHashReader struct {
	ctx  context.Context
	file *os.File
}

func (r accountHashReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(buffer)
}
