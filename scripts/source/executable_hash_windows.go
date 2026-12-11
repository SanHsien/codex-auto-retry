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

// fileIdentity changes when a file is replaced or written. changeTime
// also moves when a writer restores the size and last write time.
type fileIdentity struct {
	id         fileIDInfo
	size       uint64
	lastWrite  int64
	changeTime int64
}

// These structures match the Windows FILE_ID_INFO and FILE_STANDARD_INFO layouts.
type fileIDInfo struct {
	VolumeSerialNumber uint64
	FileID             [16]byte
}

type fileStandardInfo struct {
	AllocationSize int64
	EndOfFile      int64
	NumberOfLinks  uint32
	DeletePending  byte
	Directory      byte
	_              uint16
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
	identity fileIdentity
	hash     string
}

func resetExecutableHashCache() {
	executableHashCache.Lock()
	defer executableHashCache.Unlock()
	executableHashCache.path = ""
	executableHashCache.identity = fileIdentity{}
	executableHashCache.hash = ""
}

var queryFileInformation = windows.GetFileInformationByHandleEx

func readFileIdentity(file *os.File) (fileIdentity, error) {
	handle := windows.Handle(file.Fd())
	var id fileIDInfo
	if err := queryFileInformation(
		handle, windows.FileIdInfo, (*byte)(unsafe.Pointer(&id)), uint32(unsafe.Sizeof(id)),
	); err != nil {
		return fileIdentity{}, err
	}
	var standard fileStandardInfo
	if err := queryFileInformation(
		handle, windows.FileStandardInfo, (*byte)(unsafe.Pointer(&standard)), uint32(unsafe.Sizeof(standard)),
	); err != nil {
		return fileIdentity{}, err
	}
	var basic fileBasicInfo
	if err := queryFileInformation(
		handle, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic)),
	); err != nil {
		return fileIdentity{}, err
	}
	return fileIdentity{
		id:         id,
		size:       uint64(standard.EndOfFile),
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
	before, err := readFileIdentity(file)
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
	if after, err := readFileIdentity(file); err == nil && after == before {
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
	before, err := readFileIdentity(file)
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
	after, err := readFileIdentity(file)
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
