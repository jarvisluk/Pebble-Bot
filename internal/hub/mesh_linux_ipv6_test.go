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
				{
					Code:     "linux_ipv6_tun_hijack",
					Severity: "warn",
					Summary:  "No free preference gap",
					Detail:   "Raise the hijack rule pref before adding bypass.",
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
		if strings.Contains(js, `"fixCommand":""`) {
			t.Fatalf("expected empty fixCommand to be omitted in MeshStatus json: %s", js)
		}
	})

	t.Run("pebble-kit mesh skips non-hijack Tailscale table 52 and picks safe pref for table 2022", func(t *testing.T) {
		table52ULA := "fd7a:115c:a1e0::53 dev tailscale0 metric 1024 pref medium\nfd7a:115c:a1e0::/48 dev tailscale0 metric 1024 pref medium\n"
		table2022Default := "default dev utun1024 metric 1024 pref medium\n"

		// Tailscale table 52 + Mihomo table 2022 with UDP:4433 bypass at pref 8990: must not false-positive.
		rulesBypassed := strings.Join([]string{
			"0:\tfrom all lookup local",
			"5210:\tfrom all fwmark 0x80000/0xff0000 lookup main",
			"5270:\tfrom all lookup 52",
			"8990:\tfrom all ipproto udp sport 4433 lookup main",
			"9002:\tfrom all lookup 2022",
			"32766:\tfrom all lookup main",
		}, "\n")
		if got := mesh.AnalyzeLinuxIPv6DirectEgressWithTables(mesh.LinuxIPv6EgressDiagInput{
			ListenPort:     4433,
			IP6RulesOutput: rulesBypassed,
			TableRoutes: map[string]string{
				"52":   table52ULA,
				"2022": table2022Default,
			},
			HasTunIface: true,
		}); len(got) != 0 {
			t.Fatalf("expected no warnings when table 52 is ULA-only and table 2022 is bypassed, got %+v", got)
		}

		// Without the 8990 bypass: warns on table 2022 with safe pref strictly in (5270, 9002).
		rulesUnbypassed := strings.Join([]string{
			"0:\tfrom all lookup local",
			"5210:\tfrom all fwmark 0x80000/0xff0000 lookup main",
			"5270:\tfrom all lookup 52",
			"9002:\tfrom all lookup 2022",
			"32766:\tfrom all lookup main",
		}, "\n")
		got := mesh.AnalyzeLinuxIPv6DirectEgressWithTables(mesh.LinuxIPv6EgressDiagInput{
			ListenPort:     4433,
			IP6RulesOutput: rulesUnbypassed,
			TableRoutes: map[string]string{
				"52":   table52ULA,
				"2022": table2022Default,
			},
			HasTunIface: true,
		})
		if len(got) != 1 || got[0].Code != "linux_ipv6_tun_hijack" {
			t.Fatalf("expected single linux_ipv6_tun_hijack warning on table 2022, got %+v", got)
		}
		if !strings.Contains(got[0].Summary, "table 2022") || strings.Contains(got[0].FixCommand, "pref 5260") {
			t.Fatalf("expected warning targeting table 2022 with safe pref after 5270, got %+v", got[0])
		}
		if !strings.Contains(got[0].FixCommand, "pref 8992 ipproto udp sport 4433 lookup main") {
			t.Fatalf("expected safe bypass fix command pref 8992, got %q", got[0].FixCommand)
		}
	})
}
