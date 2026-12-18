package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeCustomHarnesses(t *testing.T) {
	reserved := map[string]bool{
		"claude":  true,
		"copilot": true,
		"kimi":    true,
		"qwen":    true,
		"minimax": true,
	}

	t.Run("valid normalization", func(t *testing.T) {
		in := []CustomHarnessConfig{
			{
				ID:            "  My_Agent-1  ",
				Label:         "  ",
				Command:       "  /usr/local/bin/my-agent  ",
				Args:          []string{" --acp ", "", "  --stdio"},
				Env:           map[string]string{" API_KEY ": "  keep-spaces  "},
				ConfigDirFlag: " --config-dir ",
				ConfigDir:     " .my-agent ",
				DefaultModels: []string{" model-a ", "", "model-b"},
				Summary:       "  Custom ACP runner  ",
			},
		}
		got, err := NormalizeCustomHarnesses(in, reserved)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("len = %d, want 1", len(got))
		}
		item := got[0]
		if item.ID != "my_agent-1" {
			t.Fatalf("ID = %q, want my_agent-1", item.ID)
		}
		if item.Label != "my_agent-1" {
			t.Fatalf("Label = %q, want default to ID", item.Label)
		}
		if item.Command != "/usr/local/bin/my-agent" {
			t.Fatalf("Command = %q", item.Command)
		}
		if !reflect.DeepEqual(item.Args, []string{"--acp", "--stdio"}) {
			t.Fatalf("Args = %#v", item.Args)
		}
		if item.Env["API_KEY"] != "  keep-spaces  " {
			t.Fatalf("Env = %#v, expected value whitespace preserved", item.Env)
		}
		if item.ConfigDirFlag != "--config-dir" || item.ConfigDir != ".my-agent" {
			t.Fatalf("ConfigDirFlag=%q ConfigDir=%q", item.ConfigDirFlag, item.ConfigDir)
		}
		if !reflect.DeepEqual(item.DefaultModels, []string{"model-a", "model-b"}) {
			t.Fatalf("DefaultModels = %#v", item.DefaultModels)
		}
		if item.Summary != "Custom ACP runner" {
			t.Fatalf("Summary = %q", item.Summary)
		}
	})

	cases := []struct {
		name    string
		in      []CustomHarnessConfig
		wantErr string
	}{
		{
			name:    "reserved builtin ID",
			in:      []CustomHarnessConfig{{ID: "Copilot", Command: "copilot"}},
			wantErr: "collides",
		},
		{
			name: "duplicate ID",
			in: []CustomHarnessConfig{
				{ID: "my-acp", Command: "a"},
				{ID: "MY-ACP", Command: "b"},
			},
			wantErr: "duplicate",
		},
		{
			name:    "invalid ID characters",
			in:      []CustomHarnessConfig{{ID: "bad id!", Command: "a"}},
			wantErr: "invalid",
		},
		{
			name:    "missing command",
			in:      []CustomHarnessConfig{{ID: "my-acp", Command: "   "}},
			wantErr: "command",
		},
		{
			name:    "command with newline",
			in:      []CustomHarnessConfig{{ID: "my-acp", Command: "foo\nbar"}},
			wantErr: "command",
		},
		{
			name:    "invalid env key",
			in:      []CustomHarnessConfig{{ID: "my-acp", Command: "a", Env: map[string]string{"123BAD": "x"}}},
			wantErr: "env",
		},
		{
			name:    "env value with NUL",
			in:      []CustomHarnessConfig{{ID: "my-acp", Command: "a", Env: map[string]string{"OK_KEY": "a\x00b"}}},
			wantErr: "env",
		},
		{
			name:    "configDirFlag missing leading dash",
			in:      []CustomHarnessConfig{{ID: "my-acp", Command: "a", ConfigDirFlag: "config-dir"}},
			wantErr: "configDirFlag",
		},
		{
			name:    "configDirFlag with space",
			in:      []CustomHarnessConfig{{ID: "my-acp", Command: "a", ConfigDirFlag: "--config dir"}},
			wantErr: "configDirFlag",
		},
		{
			name:    "configDir path traversal",
			in:      []CustomHarnessConfig{{ID: "my-acp", Command: "a", ConfigDir: "../evil"}},
			wantErr: "configDir",
		},
		{
			name:    "configDir with separator",
			in:      []CustomHarnessConfig{{ID: "my-acp", Command: "a", ConfigDir: "a/b"}},
			wantErr: "configDir",
		},
		{
			name:    "label too long",
			in:      []CustomHarnessConfig{{ID: "my-acp", Label: strings.Repeat("x", 65), Command: "a"}},
			wantErr: "label",
		},
		{
			name:    "summary too long",
			in:      []CustomHarnessConfig{{ID: "my-acp", Command: "a", Summary: strings.Repeat("s", 161)}},
			wantErr: "summary",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizeCustomHarnesses(tc.in, reserved)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestPortableCustomHarnessesLWW(t *testing.T) {
	remote := &HubConfig{
		CustomHarnesses: []CustomHarnessConfig{
			{ID: "remote-acp", Label: "Remote ACP", Command: "remote-bin", Args: []string{"--acp"}},
		},
		CustomHarnessesUpdatedAt: "2026-12-18T10:00:00Z",
	}
	bundle := ExportPortableSettings(remote, "host-remote")
	if bundle.CustomHarnesses == nil || len(*bundle.CustomHarnesses) != 1 || (*bundle.CustomHarnesses)[0].ID != "remote-acp" {
		t.Fatalf("exported CustomHarnesses = %#v", bundle.CustomHarnesses)
	}
	if bundle.CustomHarnessesUpdatedAt != "2026-12-18T10:00:00Z" {
		t.Fatalf("exported CustomHarnessesUpdatedAt = %q", bundle.CustomHarnessesUpdatedAt)
	}

	// 1. Newer remote overwrites older local.
	local := &HubConfig{
		CustomHarnesses: []CustomHarnessConfig{
			{ID: "old-acp", Label: "Old ACP", Command: "old-bin"},
		},
		CustomHarnessesUpdatedAt: "2026-12-18T09:00:00Z",
	}
	res, err := ApplyPortableWithOptions(local, bundle, PortableApplyOptions{SkipDiskPersist: true})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions error: %v", err)
	}
	if !res.Changed {
		t.Fatalf("expected Changed=true when newer remote applied")
	}
	if len(local.CustomHarnesses) != 1 || local.CustomHarnesses[0].ID != "remote-acp" {
		t.Fatalf("local.CustomHarnesses = %#v, want remote-acp", local.CustomHarnesses)
	}
	if local.CustomHarnessesUpdatedAt != "2026-12-18T10:00:00Z" {
		t.Fatalf("local.CustomHarnessesUpdatedAt = %q", local.CustomHarnessesUpdatedAt)
	}

	// 2. Older remote is ignored when local is newer.
	local.CustomHarnesses = []CustomHarnessConfig{
		{ID: "newer-local", Label: "Newer Local", Command: "new-bin"},
	}
	local.CustomHarnessesUpdatedAt = "2026-12-18T11:00:00Z"
	res, err = ApplyPortableWithOptions(local, bundle, PortableApplyOptions{SkipDiskPersist: true})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions error: %v", err)
	}
	if res.Changed {
		t.Fatalf("expected Changed=false when remote is older")
	}
	if len(local.CustomHarnesses) != 1 || local.CustomHarnesses[0].ID != "newer-local" {
		t.Fatalf("local.CustomHarnesses overwritten by older remote: %#v", local.CustomHarnesses)
	}

	// 3. Explicit empty list with newer timestamp clears local custom harnesses.
	emptyRemote := &HubConfig{
		CustomHarnesses:          nil,
		CustomHarnessesUpdatedAt: "2026-12-18T12:00:00Z",
	}
	emptyBundle := ExportPortableSettings(emptyRemote, "host-remote")
	res, err = ApplyPortableWithOptions(local, emptyBundle, PortableApplyOptions{SkipDiskPersist: true})
	if err != nil {
		t.Fatalf("ApplyPortableWithOptions error: %v", err)
	}
	if !res.Changed {
		t.Fatalf("expected Changed=true when newer empty list clears local")
	}
	if len(local.CustomHarnesses) != 0 {
		t.Fatalf("expected local.CustomHarnesses cleared, got %#v", local.CustomHarnesses)
	}
}
