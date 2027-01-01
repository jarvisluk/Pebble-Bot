//go:build linux

package memory

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
)

const (
	maxSnapInotifyWatches = 512
	maxGlobalInotifyFDs   = 128
	inotifyDirWatchMask   = syscall.IN_MODIFY | syscall.IN_CLOSE_WRITE | syscall.IN_ATTRIB |
		syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO | syscall.IN_CREATE | syscall.IN_DELETE |
		syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF
)

var activeInotifyFDs atomic.Int64

type diskWatcher struct {
	mu           sync.Mutex
	fd           int
	symlinkFiles []trackedFile
	dirty        atomic.Bool
	closed       bool
}

func newDiskWatcher(dirs []trackedDir, files []trackedFile) *diskWatcher {
	if len(dirs) == 0 || len(dirs) > maxSnapInotifyWatches {
		return nil
	}
	if activeInotifyFDs.Add(1) > maxGlobalInotifyFDs {
		activeInotifyFDs.Add(-1)
		return nil
	}
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		activeInotifyFDs.Add(-1)
		return nil
	}
	fail := func() *diskWatcher {
		_ = syscall.Close(fd)
		activeInotifyFDs.Add(-1)
		return nil
	}
	for _, d := range dirs {
		if _, err := syscall.InotifyAddWatch(fd, d.absPath, inotifyDirWatchMask); err != nil {
			return fail()
		}
	}
	// Race-free handshake: re-verify every watched directory and non-symlink file
	// after all inotify watches are armed so any change between directory discovery
	// and InotifyAddWatch cannot be missed.
	for _, d := range dirs {
		info, err := os.Lstat(d.absPath)
		if err != nil || !info.IsDir() || info.ModTime().UnixNano() != d.mtimeNano {
			return fail()
		}
	}
	var symlinks []trackedFile
	for _, f := range files {
		if f.isSymlink {
			symlinks = append(symlinks, f)
			continue
		}
		linfo, err := os.Lstat(f.absPath)
		if err != nil || linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 || linfo.ModTime().UnixNano() != f.mtimeNano || linfo.Size() != f.size {
			return fail()
		}
	}
	w := &diskWatcher{fd: fd, symlinkFiles: symlinks}
	runtime.SetFinalizer(w, (*diskWatcher).close)
	return w
}

func (w *diskWatcher) isClean() bool {
	if w == nil || w.dirty.Load() {
		return false
	}
	w.mu.Lock()
	if w.closed || w.fd < 0 || w.dirty.Load() {
		w.mu.Unlock()
		return false
	}
	// Buffer must be >= sizeof(inotify_event) + NAME_MAX + 1 (272 bytes) to avoid EINVAL.
	var buf [512]byte
	n, err := syscall.Read(w.fd, buf[:])
	if n > 0 || (err != nil && err != syscall.EAGAIN && err != syscall.EWOULDBLOCK) {
		w.dirty.Store(true)
		w.mu.Unlock()
		return false
	}
	symlinks := w.symlinkFiles
	w.mu.Unlock()
	for _, f := range symlinks {
		if linfo, lerr := os.Lstat(f.absPath); lerr != nil || linfo.Mode()&os.ModeSymlink == 0 {
			w.dirty.Store(true)
			return false
		}
		if info, serr := os.Stat(f.absPath); serr != nil || info.IsDir() || info.ModTime().UnixNano() != f.mtimeNano || info.Size() != f.size {
			w.dirty.Store(true)
			return false
		}
	}
	return true
}

func (w *diskWatcher) close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	fd := w.fd
	w.fd = -1
	w.mu.Unlock()
	runtime.SetFinalizer(w, nil)
	if fd >= 0 {
		_ = syscall.Close(fd)
	}
	activeInotifyFDs.Add(-1)
}
