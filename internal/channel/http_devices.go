package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/execplane"
	"bot-hub/internal/node"
	"cmp"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const devicesListSlowThreshold = 50 * time.Millisecond

// DevicesListMetrics captures lock-free observability counters for GET /api/devices.
type DevicesListMetrics struct {
	Calls      uint64
	EmptyCalls uint64
	SlowCalls  uint64
	TotalNs    uint64
	LastCount  int64
}

var (
	devicesListCalls      atomic.Uint64
	devicesListEmptyCalls atomic.Uint64
	devicesListSlowCalls  atomic.Uint64
	devicesListTotalNs    atomic.Uint64
	devicesListLastCount  atomic.Int64
)

// DevicesListStats returns a snapshot of GET /api/devices telemetry counters.
func DevicesListStats() DevicesListMetrics {
	return DevicesListMetrics{
		Calls:      devicesListCalls.Load(),
		EmptyCalls: devicesListEmptyCalls.Load(),
		SlowCalls:  devicesListSlowCalls.Load(),
		TotalNs:    devicesListTotalNs.Load(),
		LastCount:  devicesListLastCount.Load(),
	}
}

type DeviceWorkspaceDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	ProjectID string `json:"projectId,omitempty"`
	IsGit     bool   `json:"isGit"`
}

type DeviceViewDTO struct {
	ID                 string               `json:"id"`
	Name               string               `json:"name"`
	IsSelf             bool                 `json:"isSelf"`
	Online             bool                 `json:"online"`
	OS                 string               `json:"os,omitempty"`
	Arch               string               `json:"arch,omitempty"`
	ScheduleMode       string               `json:"scheduleMode"`
	CPUCores           int                  `json:"cpuCores,omitempty"`
	MemoryGB           int                  `json:"memoryGb,omitempty"`
	HasDiscreteGPU     bool                 `json:"hasDiscreteGpu,omitempty"`
	GPUName            string               `json:"gpuName,omitempty"`
	GPUMemoryGB        int                  `json:"gpuMemoryGb,omitempty"`
	ComputeScore       int                  `json:"computeScore,omitempty"`
	SlotCap            int                  `json:"slotCap,omitempty"`
	ActiveTaskCount    int                  `json:"activeTaskCount"`
	Load1m             float64              `json:"load1m,omitempty"`
	OnBattery          bool                 `json:"onBattery,omitempty"`
	RTTMs              int                  `json:"rttMs,omitempty"`
	Permissions        []string             `json:"permissions"`
	Harnesses          []string             `json:"harnesses"`
	RestrictWorkspaces bool                 `json:"restrictWorkspaces"`
	Workspaces         []DeviceWorkspaceDTO `json:"workspaces"`
}

func projectDeviceWorkspaces(raw []any) []DeviceWorkspaceDTO {
	out := make([]DeviceWorkspaceDTO, 0, len(raw))
	for _, item := range raw {
		switch w := item.(type) {
		case execplane.WorkspaceCap:
			out = append(out, DeviceWorkspaceDTO{
				ID:        strings.TrimSpace(w.ID),
				Name:      strings.TrimSpace(w.Name),
				Path:      strings.TrimSpace(w.Path),
				ProjectID: strings.TrimSpace(w.ProjectID),
				IsGit:     w.IsGit,
			})
		case node.NodeWorkspace:
			out = append(out, DeviceWorkspaceDTO{
				ID:        strings.TrimSpace(w.ID),
				Name:      strings.TrimSpace(w.Name),
				Path:      strings.TrimSpace(w.Path),
				ProjectID: strings.TrimSpace(w.ProjectID),
				IsGit:     w.IsGit,
			})
		case cluster.PeerWorkspace:
			isGit := w.IsGit || strings.TrimSpace(w.DefaultBranch) != "" || strings.TrimSpace(w.CurrentBranch) != "" || strings.TrimSpace(w.ProjectID) != ""
			out = append(out, DeviceWorkspaceDTO{
				ID:        strings.TrimSpace(w.ID),
				Name:      strings.TrimSpace(w.Name),
				Path:      strings.TrimSpace(w.Path),
				ProjectID: strings.TrimSpace(w.ProjectID),
				IsGit:     isGit,
			})
		}
	}
	return out
}

func (s *HTTPServer) handleListDevices(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	peers := s.currentMeshPeersSnapshot(r.Context())
	devices := make([]DeviceViewDTO, 0, len(peers))
	for _, p := range peers {
		perms := append([]string{}, p.Permissions...)
		if perms == nil {
			perms = []string{}
		}
		harnesses := append([]string{}, p.Harnesses...)
		if harnesses == nil {
			harnesses = []string{}
		}
		devices = append(devices, DeviceViewDTO{
			ID:                 strings.TrimSpace(p.ID),
			Name:               cmp.Or(strings.TrimSpace(p.Name), strings.TrimSpace(p.ID)),
			IsSelf:             p.IsSelf,
			Online:             p.Online,
			OS:                 strings.TrimSpace(p.OS),
			Arch:               strings.TrimSpace(p.Arch),
			ScheduleMode:       strings.TrimSpace(p.ScheduleMode),
			CPUCores:           p.CPUCores,
			MemoryGB:           p.MemoryGB,
			HasDiscreteGPU:     p.HasDiscreteGPU,
			GPUName:            strings.TrimSpace(p.GPUName),
			GPUMemoryGB:        p.GPUMemoryGB,
			ComputeScore:       p.ComputeScore,
			SlotCap:            p.SlotCap,
			ActiveTaskCount:    p.ActiveTaskCount,
			Load1m:             p.Load1m,
			OnBattery:          p.OnBattery,
			RTTMs:              p.RTTMs,
			Permissions:        perms,
			Harnesses:          harnesses,
			RestrictWorkspaces: p.RestrictWorkspaces,
			Workspaces:         projectDeviceWorkspaces(p.Workspaces),
		})
	}
	elapsed := time.Since(start)
	devicesListCalls.Add(1)
	devicesListTotalNs.Add(uint64(elapsed))
	devicesListLastCount.Store(int64(len(devices)))
	if len(devices) == 0 {
		devicesListEmptyCalls.Add(1)
		s.logDiag("warn", "cluster", "devices_list_empty", map[string]string{
			"latencyMs": strconv.FormatInt(elapsed.Milliseconds(), 10),
		})
	} else if elapsed >= devicesListSlowThreshold {
		devicesListSlowCalls.Add(1)
		s.logDiag("warn", "cluster", "devices_list_slow", map[string]string{
			"latencyMs": strconv.FormatInt(elapsed.Milliseconds(), 10),
			"count":     strconv.Itoa(len(devices)),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}
