//go:build windows

package main

import (
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winKernel32DLL               = windows.NewLazySystemDLL("kernel32.dll")
	procSetProcessWorkingSetSize = winKernel32DLL.NewProc("SetProcessWorkingSetSize")
)

const trimWorkingSetFlag = ^uintptr(0)

// trimProcessTreeWorkingSet asks Windows to release unneeded working-set pages
// from the desktop host process and any direct/descendant msedgewebview2.exe
// processes owned by this instance. It is non-destructive and pages fault back
// transparently when the window is reopened.
func trimProcessTreeWorkingSet() {
	if h, err := windows.GetCurrentProcess(); err == nil {
		_, _, _ = procSetProcessWorkingSetSize.Call(uintptr(h), trimWorkingSetFlag, trimWorkingSetFlag)
	}

	selfPID := uint32(os.Getpid())
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer func() { _ = windows.CloseHandle(snap) }()

	type procNode struct {
		pid  uint32
		ppid uint32
		name string
	}
	var all []procNode
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return
	}
	for {
		all = append(all, procNode{
			pid:  entry.ProcessID,
			ppid: entry.ParentProcessID,
			name: strings.ToLower(windows.UTF16ToString(entry.ExeFile[:])),
		})
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}

	descendants := map[uint32]bool{selfPID: true}
	for changed := true; changed; {
		changed = false
		for _, p := range all {
			if !descendants[p.pid] && descendants[p.ppid] {
				descendants[p.pid] = true
				changed = true
			}
		}
	}

	const access = windows.PROCESS_SET_QUOTA | windows.PROCESS_QUERY_LIMITED_INFORMATION
	for _, p := range all {
		if p.pid == selfPID || !descendants[p.pid] {
			continue
		}
		if !strings.Contains(p.name, "msedgewebview2") {
			continue
		}
		h, openErr := windows.OpenProcess(access, false, p.pid)
		if openErr != nil {
			continue
		}
		_, _, _ = procSetProcessWorkingSetSize.Call(uintptr(h), trimWorkingSetFlag, trimWorkingSetFlag)
		_ = windows.CloseHandle(h)
	}
}
