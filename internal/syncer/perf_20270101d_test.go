package syncer

import (
	"bot-hub/internal/config"
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

func TestPerf20270101d_VectorClockAppendJSONParity(t *testing.T) {
	cases := []struct {
		name string
		vc   VectorClock
	}{
		{name: "nil", vc: nil},
		{name: "empty", vc: VectorClock{}},
		{name: "single_simple", vc: VectorClock{"macbook-pro": 42}},
		{name: "single_empty_key", vc: VectorClock{"": 7}},
		{name: "single_html", vc: VectorClock{"host<tag>&\"\\end>": 3}},
		{name: "single_del_0x7f", vc: VectorClock{"host\x7fdel": 9}},
		{name: "single_line_sep", vc: VectorClock{"a\u2028b\u2029c": 5}},
		{name: "single_cjk_emoji", vc: VectorClock{"node-tokyo-🚀": 11}},
		{name: "single_invalid_utf8", vc: VectorClock{"bad\xff\xfeutf8": 13}},
		{name: "single_common_escapes", vc: VectorClock{"a\nb\rc\td\"e\\f": 17}},
		{name: "multi_simple_4", vc: VectorClock{
			"predator":    4,
			"mac-mini":    2,
			"macbook-pro": 9,
			"cloud-01":    1,
		}},
		{name: "multi_escaped_4", vc: VectorClock{
			"z<html&1>":   1,
			"a\"quoted\\": 2,
			"host-\u4e1c\u4eac": 3,
			"m\nline\t2":  4,
		}},
		{name: "multi_escaped_12", vc: func() VectorClock {
			vc := make(VectorClock, 12)
			for i := 0; i < 12; i++ {
				switch i % 4 {
				case 0:
					vc[fmt.Sprintf("host-%02d", i)] = uint64(i + 1)
				case 1:
					vc[fmt.Sprintf("host<\"%02d\">&", i)] = uint64(i + 1)
				case 2:
					vc[fmt.Sprintf("host-\u8282\u70b9-%02d-🚀", i)] = uint64(i + 1)
				case 3:
					vc[fmt.Sprintf("ctrl\x00\x08\x0c\u2028-%02d", i)] = uint64(i + 1)
				}
			}
			return vc
		}()},
	}

	// Verify every ASCII byte 0x00..0x7f.
	for b := 0; b < 0x80; b++ {
		vc := VectorClock{fmt.Sprintf("k%c!", byte(b)): uint64(b + 1)}
		want, err := json.Marshal(vc)
		if err != nil {
			t.Fatalf("byte 0x%02x json.Marshal: %v", b, err)
		}
		got := vc.appendJSON(nil)
		if !bytes.Equal(got, want) {
			t.Fatalf("byte 0x%02x mismatch:\n got: %q\nwant: %q", b, got, want)
		}
		if s := vc.MarshalJSONString(); s != string(want) {
			t.Fatalf("byte 0x%02x MarshalJSONString mismatch:\n got: %q\nwant: %q", b, s, want)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, err := json.Marshal(tc.vc)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			// json.Marshal(nil map) returns "null", while VectorClock.appendJSON preserves "{}" for nil/empty maps.
			if tc.vc == nil {
				want = []byte("{}")
			}
			got := tc.vc.appendJSON(nil)
			if !bytes.Equal(got, want) {
				t.Fatalf("appendJSON mismatch:\n got: %q\nwant: %q", got, want)
			}
			// Ensure appending onto an existing prefix preserves the prefix.
			prefix := []byte("prefix=")
			gotPrefixed := tc.vc.appendJSON(append([]byte(nil), prefix...))
			wantPrefixed := append(append([]byte(nil), prefix...), want...)
			if !bytes.Equal(gotPrefixed, wantPrefixed) {
				t.Fatalf("appendJSON with prefix mismatch:\n got: %q\nwant: %q", gotPrefixed, wantPrefixed)
			}
			if s := tc.vc.MarshalJSONString(); s != string(want) {
				t.Fatalf("MarshalJSONString mismatch:\n got: %q\nwant: %q", s, want)
			}
		})
	}
}

func makeBenchVC(n int, escaped bool) VectorClock {
	vc := make(VectorClock, n)
	for i := 0; i < n; i++ {
		if escaped {
			switch i % 3 {
			case 0:
				vc[fmt.Sprintf("node<\"%02d\">&", i)] = uint64(i + 1)
			case 1:
				vc[fmt.Sprintf("node-\u8282\u70b9-%02d", i)] = uint64(i + 1)
			case 2:
				vc[fmt.Sprintf("mac\\host-%02d\t", i)] = uint64(i + 1)
			}
		} else {
			vc[fmt.Sprintf("host-%02d", i)] = uint64(i + 1)
		}
	}
	return vc
}

func BenchmarkPerf20270101d_VectorClockAppendJSON_Simple1(b *testing.B) {
	vc := makeBenchVC(1, false)
	var buf [128]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = vc.appendJSON(buf[:0])
	}
}

func BenchmarkPerf20270101d_VectorClockAppendJSON_Simple4(b *testing.B) {
	vc := makeBenchVC(4, false)
	var buf [256]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = vc.appendJSON(buf[:0])
	}
}

func BenchmarkPerf20270101d_VectorClockAppendJSON_Escaped1(b *testing.B) {
	vc := makeBenchVC(1, true)
	var buf [128]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = vc.appendJSON(buf[:0])
	}
}

func BenchmarkPerf20270101d_VectorClockAppendJSON_Escaped4(b *testing.B) {
	vc := makeBenchVC(4, true)
	var buf [256]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = vc.appendJSON(buf[:0])
	}
}

func BenchmarkPerf20270101d_VectorClockAppendJSON_Escaped12(b *testing.B) {
	vc := makeBenchVC(12, true)
	var buf [512]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = vc.appendJSON(buf[:0])
	}
}

func BenchmarkPerf20270101d_ExportPortableCoalesced_Sequential(b *testing.B) {
	s := &Syncer{hostID: "macbook-pro"}
	bundle := makeBenchPortableBundle()
	exportFn := func(_ string) config.PortableBundle {
		return bundle
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, err := s.ExportPortableCoalesced(exportFn)
		if err != nil || len(snap.JSONBytes) == 0 || snap.ETag == "" {
			b.Fatalf("unexpected export result: len=%d etag=%q err=%v", len(snap.JSONBytes), snap.ETag, err)
		}
	}
}
