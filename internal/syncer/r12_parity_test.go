package syncer

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestR12_MarshalManifestJSONParity(t *testing.T) {
	cases := []*Manifest{
		nil,
		{HostID: "h1", GeneratedAt: "2026-12-18T00:00:00Z", Files: nil},
		{HostID: "h1", GeneratedAt: "2026-12-18T00:00:00Z", Files: []FileEntry{}},
		{
			HostID:      "host-<1>&\"quote\"",
			GeneratedAt: "2026-12-18T00:00:00Z",
			Files: []FileEntry{
				{
					Path:        "workspaces/bot-1/notes <a&b>.md",
					Size:        1234,
					ModTimeUnix: 1700000000,
					SHA256:      "abcdef0123456789",
					VC:          VectorClock{"host-a": 3, "host-b": 1},
					UpdatedBy:   "host-a",
					UpdatedAt:   "2026-12-18T00:00:00Z",
				},
				{
					Path:        "workspaces/bot-1/deleted.md",
					Size:        0,
					ModTimeUnix: 1700000001,
					SHA256:      "",
					Deleted:     true,
				},
			},
		},
	}

	for i, m := range cases {
		got, err := MarshalManifestJSON(m)
		if err != nil {
			t.Fatalf("case %d: MarshalManifestJSON err: %v", i, err)
		}
		ref, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("case %d: json.Marshal err: %v", i, err)
		}
		if !bytes.Equal(got, ref) {
			t.Fatalf("case %d mismatch:\ngot: %s\nref: %s", i, string(got), string(ref))
		}
	}
}
