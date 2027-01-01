//go:build darwin && cgo

package runtimeenv

/*
#include <mach/mach.h>
#include <libproc.h>
#include <stdint.h>

static uint64_t pebble_self_rss_bytes(void) {
    mach_task_basic_info_data_t info;
    mach_msg_type_number_t count = MACH_TASK_BASIC_INFO_COUNT;
    kern_return_t kr = task_info(mach_task_self(), MACH_TASK_BASIC_INFO, (task_info_t)&info, &count);
    if (kr != KERN_SUCCESS) {
        return 0;
    }
    return (uint64_t)info.resident_size;
}

static uint64_t pebble_pid_rss_bytes(int pid) {
    if (pid <= 0) {
        return 0;
    }
    struct proc_taskinfo pti;
    int ret = proc_pidinfo(pid, PROC_PIDTASKINFO, 0, &pti, sizeof(pti));
    if (ret <= 0) {
        return 0;
    }
    return (uint64_t)pti.pti_resident_size;
}
*/
import "C"

import (
	"os"
	"syscall"
)

func readSelfRSSBytes() uint64 {
	return uint64(C.pebble_self_rss_bytes())
}

func readProcessRSSBytes(pid int) uint64 {
	if pid <= 0 {
		return 0
	}
	return uint64(C.pebble_pid_rss_bytes(C.int(pid)))
}

func readSelfFDUsage() (openFDs int, maxFDs uint64) {
	if entries, err := os.ReadDir("/dev/fd"); err == nil {
		openFDs = len(entries)
	}
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil {
		maxFDs = rl.Cur
	}
	return openFDs, maxFDs
}
