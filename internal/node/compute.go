package node

import (
	"bytes"
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const (
	computeCacheTTL  = 5 * time.Minute
	load1mCacheTTL   = 8 * time.Second
	availMemCacheTTL = 5 * time.Second
)

// ComputeProfile summarizes a host's hardware capabilities for AI model
// placement (local ASR & local vector embedding scheduling) and cross-machine
// sub-task scatter scheduling.
type ComputeProfile struct {
	CPUCores          int     `json:"cpuCores,omitempty"`
	MemoryGB          int     `json:"memoryGb,omitempty"`
	AvailableMemoryMB int     `json:"availableMemoryMb,omitempty"`
	HasDiscreteGPU    bool    `json:"hasDiscreteGpu,omitempty"`
	GPUName           string  `json:"gpuName,omitempty"`
	GPUMemoryGB       int     `json:"gpuMemoryGb,omitempty"`
	ComputeScore      int     `json:"computeScore,omitempty"`
	OS                string  `json:"os,omitempty"`
	Arch              string  `json:"arch,omitempty"`
	SlotCap           int     `json:"slotCap,omitempty"`
	Load1m            float64 `json:"load1m,omitempty"`
}

var computeCache = struct {
	mu      sync.Mutex
	val     ComputeProfile
	checked time.Time
}{}

var load1mCache = struct {
	mu      sync.Mutex
	val     float64
	checked time.Time
}{}

// ComputeSlotCap computes a conservative heavy build/test concurrency slot cap
// aligned with scripts/heavy_slot.py.
func ComputeSlotCap(cpuCores, memoryGB int) int {
	if memoryGB >= 40 && cpuCores >= 14 {
		return 2
	}
	if memoryGB >= 24 && cpuCores >= 8 {
		return 2
	}
	return 1
}

// DetectLoad1m returns the host's 1-minute load average with an 8-second cache
// TTL so status heartbeats remain fast and non-blocking. Returns 0 on
// unsupported operating systems or read failures.
func DetectLoad1m() float64 {
	now := time.Now()
	load1mCache.mu.Lock()
	if !load1mCache.checked.IsZero() && now.Sub(load1mCache.checked) < load1mCacheTTL {
		v := load1mCache.val
		load1mCache.mu.Unlock()
		return v
	}
	load1mCache.mu.Unlock()

	v := detectLoad1mUncached()
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		v = 0
	}
	load1mCache.mu.Lock()
	load1mCache.val = v
	load1mCache.checked = time.Now()
	load1mCache.mu.Unlock()
	return v
}

func detectLoad1mUncached() float64 {
	switch runtime.GOOS {
	case "linux":
		raw, err := os.ReadFile("/proc/loadavg")
		if err != nil {
			return 0
		}
		fields := strings.Fields(string(raw))
		if len(fields) == 0 {
			return 0
		}
		v, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			return 0
		}
		return v
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sysctl", "-n", "vm.loadavg")
		procutil.HideWindow(cmd)
		out, err := cmd.Output()
		if err != nil {
			return 0
		}
		cleaned := strings.Trim(strings.TrimSpace(string(out)), "{}")
		fields := strings.Fields(cleaned)
		if len(fields) == 0 {
			return 0
		}
		v, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			return 0
		}
		return v
	default:
		return 0
	}
}

var availMemCache = struct {
	mu      sync.Mutex
	valMB   int
	checked time.Time
}{}
// ComputeHostScore computes a deterministic priority score favoring plugged-in
// hosts with discrete GPUs, larger memory, and more CPU cores.
func ComputeHostScore(p ComputeProfile, onBattery bool, goos, goarch string) int {
	score := 0
	if !onBattery {
		score += 400
	} else {
		score -= 250
	}
	if p.HasDiscreteGPU {
		vram := p.GPUMemoryGB
		if vram < 0 {
			vram = 0
		}
		if vram > 64 {
			vram = 64
		}
		score += 500 + vram*12
	} else if strings.EqualFold(goos, "darwin") && strings.EqualFold(goarch, "arm64") {
		// Apple Silicon unified memory + Metal/ANE provides strong local inference.
		score += 220
	}
	ram := p.MemoryGB
	if ram < 0 {
		ram = 0
	}
	if ram > 256 {
		ram = 256
	}
	score += ram * 4
	cores := p.CPUCores
	if cores < 0 {
		cores = 0
	}
	if cores > 64 {
		cores = 64
	}
	score += cores * 8
	if score < 1 {
		score = 1
	}
	return score
}

var computeProbeMu sync.Mutex

// DetectComputeProfile probes local CPU, RAM, and discrete GPU hardware with a
// 5-minute cache so status heartbeats remain zero-overhead.
func DetectComputeProfile(onBattery bool) ComputeProfile {
	now := time.Now()
	computeCache.mu.Lock()
	if !computeCache.checked.IsZero() && now.Sub(computeCache.checked) < computeCacheTTL {
		p := computeCache.val
		computeCache.mu.Unlock()
		p.OS = runtime.GOOS
		p.Arch = runtime.GOARCH
		p.SlotCap = ComputeSlotCap(p.CPUCores, p.MemoryGB)
		p.Load1m = DetectLoad1m()
		p.AvailableMemoryMB = DetectAvailableMemoryMB()
		p.ComputeScore = ComputeHostScore(p, onBattery, runtime.GOOS, runtime.GOARCH)
		return p
	}
	computeCache.mu.Unlock()

	computeProbeMu.Lock()
	computeCache.mu.Lock()
	if !computeCache.checked.IsZero() && time.Since(computeCache.checked) < computeCacheTTL {
		p := computeCache.val
		computeCache.mu.Unlock()
		computeProbeMu.Unlock()
		p.OS = runtime.GOOS
		p.Arch = runtime.GOARCH
		p.SlotCap = ComputeSlotCap(p.CPUCores, p.MemoryGB)
		p.Load1m = DetectLoad1m()
		p.AvailableMemoryMB = DetectAvailableMemoryMB()
		p.ComputeScore = ComputeHostScore(p, onBattery, runtime.GOOS, runtime.GOARCH)
		return p
	}
	computeCache.mu.Unlock()

	p := detectComputeProfileUncached()
	computeCache.mu.Lock()
	computeCache.val = p
	computeCache.checked = time.Now()
	computeCache.mu.Unlock()
	computeProbeMu.Unlock()

	p.OS = runtime.GOOS
	p.Arch = runtime.GOARCH
	p.SlotCap = ComputeSlotCap(p.CPUCores, p.MemoryGB)
	p.Load1m = DetectLoad1m()
	p.AvailableMemoryMB = DetectAvailableMemoryMB()
	p.ComputeScore = ComputeHostScore(p, onBattery, runtime.GOOS, runtime.GOARCH)
	return p
}

// DetectAvailableMemoryMB returns a lightly cached (5s) snapshot of host
// available physical memory in MiB for live node heartbeats.
func DetectAvailableMemoryMB() int {
	now := time.Now()
	availMemCache.mu.Lock()
	if !availMemCache.checked.IsZero() && now.Sub(availMemCache.checked) < availMemCacheTTL {
		v := availMemCache.valMB
		availMemCache.mu.Unlock()
		return v
	}
	availMemCache.mu.Unlock()

	mb := detectAvailableMemoryMBUncached()
	availMemCache.mu.Lock()
	availMemCache.valMB = mb
	availMemCache.checked = time.Now()
	availMemCache.mu.Unlock()
	return mb
}

func detectAvailableMemoryMBUncached() int {
	switch runtime.GOOS {
	case "linux":
		raw, err := os.ReadFile("/proc/meminfo")
		if err != nil {
			return 0
		}
		return parseLinuxMemAvailableMB(string(raw))
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		cmd := exec.CommandContext(ctx, "vm_stat")
		procutil.HideWindow(cmd)
		out, err := cmd.Output()
		if err != nil {
			return 0
		}
		return parseDarwinVMStatAvailableMB(string(out))
	}
	return 0
}

func parseLinuxMemAvailableMB(meminfo string) int {
	var availKB, freeKB, buffersKB, cachedKB int64
	for _, line := range strings.Split(meminfo, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || v < 0 {
			continue
		}
		switch fields[0] {
		case "MemAvailable:":
			availKB = v
		case "MemFree:":
			freeKB = v
		case "Buffers:":
			buffersKB = v
		case "Cached:":
			cachedKB = v
		}
	}
	if availKB > 0 {
		return int(availKB / 1024)
	}
	if sum := freeKB + buffersKB + cachedKB; sum > 0 {
		return int(sum / 1024)
	}
	return 0
}

func parseDarwinVMStatAvailableMB(out string) int {
	pageSize := int64(os.Getpagesize())
	if pageSize <= 0 {
		pageSize = 4096
	}
	var availPages int64
	for _, line := range strings.Split(out, "\n") {
		if idx := strings.Index(line, "page size of "); idx >= 0 {
			rest := line[idx+len("page size of "):]
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				if ps, err := strconv.ParseInt(fields[0], 10, 64); err == nil && ps > 0 {
					pageSize = ps
				}
			}
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		label := strings.TrimSpace(line[:colon])
		switch label {
		case "Pages free", "Pages inactive", "Pages speculative", "Pages purgeable":
			valStr := strings.TrimSuffix(strings.TrimSpace(line[colon+1:]), ".")
			if pages, err := strconv.ParseInt(valStr, 10, 64); err == nil && pages > 0 {
				availPages += pages
			}
		}
	}
	if availPages <= 0 {
		return 0
	}
	return int((availPages * pageSize) >> 20)
}

func detectComputeProfileUncached() ComputeProfile {
	cores := runtime.NumCPU()
	memGB := detectMemoryGB()
	p := ComputeProfile{
		CPUCores: cores,
		MemoryGB: memGB,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		SlotCap:  ComputeSlotCap(cores, memGB),
	}
	hasGPU, gpuName, gpuMemGB := detectDiscreteGPU()
	p.HasDiscreteGPU = hasGPU
	p.GPUName = gpuName
	p.GPUMemoryGB = gpuMemGB
	return p
}

func detectMemoryGB() int {
	switch runtime.GOOS {
	case "linux":
		raw, err := os.ReadFile("/proc/meminfo")
		if err != nil {
			return 0
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "MemTotal:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil && kb > 0 {
						gb := int((kb + (1<<19)) >> 20)
						if gb < 1 {
							gb = 1
						}
						return gb
					}
				}
			}
		}
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sysctl", "-n", "hw.memsize")
		procutil.HideWindow(cmd)
		out, err := cmd.Output()
		if err == nil {
			if bytesVal, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil && bytesVal > 0 {
				gb := int((bytesVal + (1 << 29)) >> 30)
				if gb < 1 {
					gb = 1
				}
				return gb
			}
		}
	}
	return 0
}

func detectDiscreteGPU() (bool, string, int) {
	switch runtime.GOOS {
	case "linux":
		if ok, name, vram := detectNvidiaSMI(); ok {
			return true, name, vram
		}
		if ok, name := detectLinuxDRMDiscreteGPU(); ok {
			return true, name, 0
		}
	case "windows":
		if ok, name, vram := detectNvidiaSMI(); ok {
			return true, name, vram
		}
	case "darwin":
		if runtime.GOARCH == "arm64" {
			return false, "Apple Silicon GPU", 0
		}
	}
	return false, "", 0
}

func detectNvidiaSMI() (bool, string, int) {
	path, err := exec.LookPath("nvidia-smi")
	if err != nil || path == "" {
		return false, "", 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--query-gpu=name,memory.total", "--format=csv,noheader,nounits")
	procutil.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return false, "", 0
	}
	var bestName string
	bestMemMB := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.Split(line, ",")
		if len(parts) < 1 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name == "" {
			continue
		}
		memMB := 0
		if len(parts) >= 2 {
			if v, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil && v > 0 {
				memMB = v
			}
		}
		if bestName == "" || memMB > bestMemMB {
			bestName = name
			bestMemMB = memMB
		}
	}
	if bestName == "" {
		return false, "", 0
	}
	vramGB := 0
	if bestMemMB > 0 {
		vramGB = (bestMemMB + 512) / 1024
		if vramGB < 1 {
			vramGB = 1
		}
	}
	return true, bestName, vramGB
}

func detectLinuxDRMDiscreteGPU() (bool, string) {
	entries, err := os.ReadDir("/sys/class/drm")
	if err != nil {
		return false, ""
	}
	for _, ent := range entries {
		name := ent.Name()
		if !strings.HasPrefix(name, "card") || strings.Contains(name, "-") {
			continue
		}
		vendorRaw, err := os.ReadFile(filepath.Join("/sys/class/drm", name, "device", "vendor"))
		if err != nil {
			continue
		}
		vendor := strings.ToLower(strings.TrimSpace(string(vendorRaw)))
		switch vendor {
		case "0x10de":
			return true, "NVIDIA GPU"
		case "0x1002":
			return true, "AMD Radeon GPU"
		}
	}
	return false, ""
}
