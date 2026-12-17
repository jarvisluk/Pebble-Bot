//go:build darwin

package intranet

import (
	"bytes"
	"fmt"
	"testing"
)

func BenchmarkR7ParseLsofListenOutput(b *testing.B) {
	var buf bytes.Buffer
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&buf, "p%d\ncnode\\x20server\nn127.0.0.1:%d\nn[::1]:%d\n", 1000+i, 3000+i, 4000+i)
	}
	raw := buf.Bytes()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ports := parseLsofListenOutput(raw)
		if len(ports) != 120 {
			b.Fatalf("got %d ports", len(ports))
		}
	}
}
