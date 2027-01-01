//go:build darwin

package memory

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
)

const maxSnapKqueueFDs, maxGlobalKqueueFDs, vnodeWatchMask = 512, 2048, syscall.NOTE_DELETE | syscall.NOTE_WRITE | syscall.NOTE_EXTEND | syscall.NOTE_ATTRIB | syscall.NOTE_LINK | syscall.NOTE_RENAME | syscall.NOTE_REVOKE

var activeKqueueFDs atomic.Int64

type diskWatcher struct {
	mu           sync.Mutex
	kq           int
	fds          []int
	symlinkFiles []trackedFile
	dirty        atomic.Bool
	closed       bool
}

func newDiskWatcher(dirs []trackedDir, files []trackedFile) *diskWatcher {
	var nonSymlinks, symlinks []trackedFile
	for _, f := range files {
		if f.isSymlink {
			symlinks = append(symlinks, f)
		} else {
			nonSymlinks = append(nonSymlinks, f)
		}
	}
	needed := int64(len(dirs) + len(nonSymlinks) + 1)
	if needed <= 1 || needed > maxSnapKqueueFDs {
		return nil
	}
	if activeKqueueFDs.Add(needed) > maxGlobalKqueueFDs {
		activeKqueueFDs.Add(-needed)
		return nil
	}
	kq, err := syscall.Kqueue()
	if err != nil {
		activeKqueueFDs.Add(-needed)
		return nil
	}
	syscall.CloseOnExec(kq)
	fds, changes := make([]int, 0, len(dirs)+len(nonSymlinks)), make([]syscall.Kevent_t, 0, len(dirs)+len(nonSymlinks))
	fail := func() *diskWatcher {
		for _, fd := range fds {
			_ = syscall.Close(fd)
		}
		_ = syscall.Close(kq)
		activeKqueueFDs.Add(-needed)
		return nil
	}
	var st syscall.Stat_t
	for _, d := range dirs {
		fd, err := syscall.Open(d.absPath, syscall.O_EVTONLY|syscall.O_CLOEXEC, 0)
		if err != nil {
			return fail()
		}
		fds = append(fds, fd)
		if err := syscall.Fstat(fd, &st); err != nil || (st.Mode&syscall.S_IFMT) != syscall.S_IFDIR || st.Mtimespec.Nano() != d.mtimeNano {
			return fail()
		}
		changes = append(changes, syscall.Kevent_t{Ident: uint64(fd), Filter: syscall.EVFILT_VNODE, Flags: syscall.EV_ADD | syscall.EV_CLEAR, Fflags: vnodeWatchMask})
	}
	for _, f := range nonSymlinks {
		fd, err := syscall.Open(f.absPath, syscall.O_EVTONLY|syscall.O_CLOEXEC, 0)
		if err != nil {
			return fail()
		}
		fds = append(fds, fd)
		if err := syscall.Fstat(fd, &st); err != nil || (st.Mode&syscall.S_IFMT) != syscall.S_IFREG || st.Mtimespec.Nano() != f.mtimeNano || st.Size != f.size {
			return fail()
		}
		changes = append(changes, syscall.Kevent_t{Ident: uint64(fd), Filter: syscall.EVFILT_VNODE, Flags: syscall.EV_ADD | syscall.EV_CLEAR, Fflags: vnodeWatchMask})
	}
	if len(changes) > 0 {
		if _, err := syscall.Kevent(kq, changes, nil, nil); err != nil {
			return fail()
		}
	}
	w := &diskWatcher{kq: kq, fds: fds, symlinkFiles: symlinks}
	runtime.SetFinalizer(w, (*diskWatcher).close)
	return w
}
func (w *diskWatcher) isClean() bool {
	if w == nil || w.dirty.Load() {
		return false
	}
	w.mu.Lock()
	if w.closed || w.dirty.Load() {
		w.mu.Unlock()
		return false
	}
	var ev [1]syscall.Kevent_t
	var zero syscall.Timespec
	n, err := syscall.Kevent(w.kq, nil, ev[:], &zero)
	if err != nil || n > 0 {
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
	kq, fds := w.kq, w.fds
	w.kq, w.fds = -1, nil
	w.mu.Unlock()
	runtime.SetFinalizer(w, nil)
	for _, fd := range fds {
		_ = syscall.Close(fd)
	}
	zzIf(kq >= 0, func() { _ = syscall.Close(kq) })
	activeKqueueFDs.Add(-int64(len(fds) + 1))
}
