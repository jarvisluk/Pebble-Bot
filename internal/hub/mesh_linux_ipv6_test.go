package hub

import (
	"bot-hub/internal/config"
	"encoding/json"
	"github.com/jarvisluk/pebble-kit/mesh"
	"strings"
	"testing"
)

func TestMeshLinuxFwmarkConfigAndStatusJSON(t *testing.T) {
	t.Run("config value and env override", func(t *testing.T) {
		cfg := &config.MeshConfig{LinuxFwmark: 0x1622}
		if got := cfg.EffectiveLinuxFwmark(); got != 0x1622 {
			t.Fatalf("expected 0x1622 from config, got 0x%x", got)
		}
		t.Setenv("PEBBLE_MESH_LINUX_FWMARK", "0x2022")
		if got := cfg.EffectiveLinuxFwmark(); got != 0x2022 {
			t.Fatalf("expected hex env override 0x2022, got 0x%x", got)
		}
		t.Setenv("PEBBLE_MESH_LINUX_FWMARK", "5666")
		if got := cfg.EffectiveLinuxFwmark(); got != 5666 {
			t.Fatalf("expected decimal env override 5666, got %d", got)
		}
		t.Setenv("PEBBLE_MESH_LINUX_FWMARK", "not-a-number")
		if got := cfg.EffectiveLinuxFwmark(); got != 0x1622 {
			t.Fatalf("expected fallback to config 0x1622 on invalid env, got 0x%x", got)
		}
	})

	t.Run("MeshStatus serializes linuxFwmark and ipv6DirectWarnings", func(t *testing.T) {
		st := MeshStatus{
			Enabled:     true,
			LinuxFwmark: 0x1622,
			IPv6DirectWarnings: []mesh.IPv6DirectWarning{
				{
					Code:       "linux_ipv6_tun_hijack",
					Severity:   "warn",
					Summary:    "Linux TUN policy routing hijack",
					FixCommand: "sudo ip -6 rule add pref 8990 ipproto udp sport 4433 lookup main",
				},
			},
		}
		raw, err := json.Marshal(st)
		if err != nil {
			t.Fatalf("marshal MeshStatus: %v", err)
		}
		js := string(raw)
		if !strings.Contains(js, `"linuxFwmark":5666`) || !strings.Contains(js, `"linux_ipv6_tun_hijack"`) {
			t.Fatalf("unexpected MeshStatus json: %s", js)
		}
	})
}
