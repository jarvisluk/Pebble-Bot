//go:build linux || darwin

package main

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type fallbackSingleInstanceGuard struct {
	lockFile *os.File
	listener net.Listener
	sockPath string
	closeMu  sync.Mutex
	closed   bool
}

func fallbackSingleInstancePaths(dir string) (lockPath, sockPath string) {
	baseDir := dir
	if baseDir == "" {
		baseDir = os.TempDir()
	}
	lockPath = filepath.Join(baseDir, "desktop-single-instance.lock")
	sockPath = filepath.Join(baseDir, "desktop-single-instance.sock")
	// Unix domain socket paths are limited to ~104-108 bytes across Darwin/Linux.
	if len(sockPath) > 96 {
		uid := desktopSingleInstanceUniqueID(dir)
		sockPath = filepath.Join(os.TempDir(), uid+".sock")
		lockPath = filepath.Join(os.TempDir(), uid+".lock")
	}
	return lockPath, sockPath
}

// acquireFallbackSingleInstance provides process-level single-instance locking and
// wake-up handoff via flock + local Unix socket when Wails's D-Bus single-instance
// backend is unavailable (e.g., Linux without DBUS_SESSION_BUS_ADDRESS).
func acquireFallbackSingleInstance(
	dir string,
	args []string,
	startHidden bool,
	onSecond func(application.SecondInstanceData),
) (*fallbackSingleInstanceGuard, bool, error) {
	lockPath, sockPath := fallbackSingleInstancePaths(dir)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			notifyFallbackSingleInstance(sockPath, args, startHidden)
			return nil, true, nil
		}
		return nil, false, err
	}

	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		// Still keep the flock so no duplicate instance launches even if socket bind fails.
		return &fallbackSingleInstanceGuard{lockFile: f}, false, nil
	}
	_ = os.Chmod(sockPath, 0o600)

	g := &fallbackSingleInstanceGuard{
		lockFile: f,
		listener: ln,
		sockPath: sockPath,
	}
	go g.serve(ln, onSecond)
	return g, false, nil
}

func (g *fallbackSingleInstanceGuard) serve(ln net.Listener, onSecond func(application.SecondInstanceData)) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
			var data application.SecondInstanceData
			if err := json.NewDecoder(c).Decode(&data); err == nil && onSecond != nil {
				onSecond(data)
			}
		}(conn)
	}
}

func (g *fallbackSingleInstanceGuard) Close() {
	if g == nil {
		return
	}
	g.closeMu.Lock()
	if g.closed {
		g.closeMu.Unlock()
		return
	}
	g.closed = true
	ln := g.listener
	sockPath := g.sockPath
	f := g.lockFile
	g.listener = nil
	g.lockFile = nil
	g.closeMu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	if sockPath != "" {
		_ = os.Remove(sockPath)
	}
	if f != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
}

func notifyFallbackSingleInstance(sockPath string, args []string, startHidden bool) {
	if sockPath == "" {
		return
	}
	payload := application.SecondInstanceData{
		Args: args,
	}
	if wd, err := os.Getwd(); err == nil {
		payload.WorkingDir = wd
	}
	if startHidden {
		payload.AdditionalData = map[string]string{"startHidden": "1"}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	// Brief retry handles the tiny window where primary acquired flock just before Listen().
	for attempt := 0; attempt < 5; attempt++ {
		conn, err := net.DialTimeout("unix", sockPath, 500*time.Millisecond)
		if err == nil {
			_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
			_, _ = conn.Write(raw)
			_ = conn.Close()
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
}
