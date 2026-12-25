package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	maxLogBytes = 5 * 1024 * 1024
	maxLogFiles = 4 // active log plus three bounded backups
	// "2006/01/02 15:04:05 " plus the trailing newline
	logPrefixBytes = 21
)

type safeLogger struct {
	mu     sync.Mutex
	file   *os.File
	logger *log.Logger
	path   string
	size   int64
}

func newSafeLogger(path string) (*safeLogger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// Remove any backup beyond the supported retention window left by an older
	// build before opening the active log.
	_ = os.Remove(path + "." + strconv.Itoa(maxLogFiles))
	if info, err := os.Stat(path); err == nil && info.Size() > maxLogBytes {
		rotateLogFiles(path)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	result := &safeLogger{path: path}
	result.useFile(file)
	return result, nil
}

func (l *safeLogger) useFile(file *os.File) {
	l.file = file
	l.logger = log.New(io.Writer(file), "", log.Ldate|log.Ltime|log.LUTC)
	l.size = 0
	if info, err := file.Stat(); err == nil {
		l.size = info.Size()
	}
}

// rotateLocked applies the size limit while the service runs. The daemon can
// stay up for weeks, so rotating only at startup left the log unbounded.
func (l *safeLogger) rotateLocked() {
	if err := l.file.Close(); err != nil {
		return
	}
	rotateLogFiles(l.path)
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		// Keep the service running without a log rather than stopping it.
		l.logger = log.New(io.Discard, "", 0)
		l.size = 0
		return
	}
	l.useFile(file)
}

func rotateLogFiles(path string) {
	_ = os.Remove(path + "." + strconv.Itoa(maxLogFiles))
	for index := maxLogFiles - 2; index >= 1; index-- {
		source := path + "." + strconv.Itoa(index)
		destination := path + "." + strconv.Itoa(index+1)
		_ = os.Remove(destination)
		_ = os.Rename(source, destination)
	}
	_ = os.Remove(path + ".1")
	_ = os.Rename(path, path+".1")
}

func (l *safeLogger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.file.Close()
}

func (l *safeLogger) Printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Keep each record on one line: values interpolated into the message can come
	// from outside the process, and a raw CR/LF would let them forge log entries.
	message := fmt.Sprintf(format, args...)
	message = strings.ReplaceAll(message, "\r", "\\r")
	message = strings.ReplaceAll(message, "\n", "\\n")
	if l.size > maxLogBytes {
		l.rotateLocked()
	}
	l.logger.Print(message)
	l.size += int64(len(message)) + logPrefixBytes
}

func shortThreadID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return fmt.Sprintf("%s...", id[:8])
}
