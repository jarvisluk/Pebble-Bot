package channel

import (
	"bot-hub/internal/config"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandleListDevicesIncludesHardwareAndActiveTaskCount(t *testing.T) {
	t.Parallel()
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1"})
	req := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	rec := httptest.NewRecorder()
	s.handleListDevices(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/devices status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var raw struct {
		Devices []map[string]any `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode response: %v (body=%s)", err, rec.Body.String())
	}
	if len(raw.Devices) == 0 {
		t.Fatalf("expected at least 1 device (self), got 0 (body=%s)", rec.Body.String())
	}
	self := raw.Devices[0]
	val, ok := self["activeTaskCount"]
	if !ok {
		t.Fatalf("expected activeTaskCount key to always be present (even when 0), got %v", self)
	}
	if num, ok := val.(float64); !ok || num != 0 {
		t.Fatalf("expected activeTaskCount = 0, got %#v", val)
	}

	// Verify DeviceViewDTO JSON marshaling preserves all hardware/load fields
	// and explicitly encodes activeTaskCount: 0 while omitting unset optional fields.
	dto := DeviceViewDTO{
		ID:              "predator-1",
		Name:            "Predator",
		Online:          true,
		OS:              "linux",
		Arch:            "amd64",
		ScheduleMode:    "auto",
		CPUCores:        24,
		MemoryGB:        64,
		HasDiscreteGPU:  true,
		GPUName:         "RTX 4090",
		GPUMemoryGB:     24,
		ComputeScore:    950,
		SlotCap:         4,
		ActiveTaskCount: 0,
		Load1m:          1.25,
		OnBattery:       true,
		RTTMs:           12,
		Permissions:     []string{"agent"},
		Harnesses:       []string{"codex"},
		Workspaces:      []DeviceWorkspaceDTO{},
	}
	encoded, err := json.Marshal(dto)
	if err != nil {
		t.Fatalf("marshal DeviceViewDTO: %v", err)
	}
	sEncoded := string(encoded)
	for _, want := range []string{
		`"cpuCores":24`,
		`"memoryGb":64`,
		`"hasDiscreteGpu":true`,
		`"gpuName":"RTX 4090"`,
		`"gpuMemoryGb":24`,
		`"computeScore":950`,
		`"slotCap":4`,
		`"activeTaskCount":0`,
		`"load1m":1.25`,
		`"onBattery":true`,
		`"rttMs":12`,
	} {
		if !strings.Contains(sEncoded, want) {
			t.Fatalf("DeviceViewDTO JSON missing %s: %s", want, sEncoded)
		}
	}
}

func TestHandleListDevicesRecordsObservabilityMetrics(t *testing.T) {
	before := DevicesListStats()
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1"})
	req := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	rec := httptest.NewRecorder()
	s.handleListDevices(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/devices status = %d, body = %s", rec.Code, rec.Body.String())
	}
	after := DevicesListStats()
	if after.Calls <= before.Calls {
		t.Fatalf("expected DevicesListStats.Calls to increment: before=%d after=%d", before.Calls, after.Calls)
	}
	if after.LastCount < 1 {
		t.Fatalf("expected DevicesListStats.LastCount >= 1, got %d", after.LastCount)
	}
}

func BenchmarkHandleListDevices(b *testing.B) {
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1"})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
		rec := httptest.NewRecorder()
		s.handleListDevices(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}
