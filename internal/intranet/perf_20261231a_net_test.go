//go:build linux

package intranet

import (
	"context"
	"testing"
)

func BenchmarkParseProcNetLocalAddr(b *testing.B) {
	addrs := []string{
		"0100007F:0ED1",
		"00000000:1F90",
		"0100A8C0:0050",
		"00000000000000000000000001000000:0ED1",
		"00000000000000000000000000000000:2328",
		"0000000000000000FFFF00000100007F:0BB8",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = parseProcNetLocalAddr(addrs[i%len(addrs)])
	}
}

func BenchmarkListOSListeningPorts(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = listOSListeningPorts(ctx)
	}
}

func TestParseProcNetLocalAddrParity(t *testing.T) {
	cases := []struct {
		raw    string
		wantP  int
		wantOK bool
	}{
		{"0100007F:0ED1", 3793, true},
		{"00000000:1F90", 8080, true},
		{"0100A8C0:0050", 0, false},
		{"00000000000000000000000001000000:0ED1", 3793, true},
		{"00000000000000000000000000000000:2328", 9000, true},
		{"0000000000000000FFFF00000100007F:0BB8", 3000, true},
		{"0000000000000000FFFF000000000000:0BB8", 3000, true},
		{"0000000000000000FFFF00000100A8C0:0BB8", 0, false},
		{"0100007F:0000", 0, false},
		{"0100007F:ZZZZ", 0, false},
		{"0100007F:0050:EXTRA", 0, false},
		{"no-colon", 0, false},
	}
	for _, tc := range cases {
		gotP, gotOK := parseProcNetLocalAddr(tc.raw)
		if gotP != tc.wantP || gotOK != tc.wantOK {
			t.Errorf("parseProcNetLocalAddr(%q) = (%d, %v), want (%d, %v)", tc.raw, gotP, gotOK, tc.wantP, tc.wantOK)
		}
		gotPB, gotOKB := parseProcNetLocalAddrBytes([]byte(tc.raw))
		if gotPB != tc.wantP || gotOKB != tc.wantOK {
			t.Errorf("parseProcNetLocalAddrBytes(%q) = (%d, %v), want (%d, %v)", tc.raw, gotPB, gotOKB, tc.wantP, tc.wantOK)
		}
	}
}
