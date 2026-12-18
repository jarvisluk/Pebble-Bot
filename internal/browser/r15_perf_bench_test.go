package browser

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func r15ScanCDPJSONValueBefore(data []byte, i int) (int, bool) {
	if i >= len(data) {
		return 0, false
	}
	switch data[i] {
	case '"':
		i++
		for i < len(data) {
			c := data[i]
			if c == '"' {
				return i + 1, true
			}
			if c == '\\' {
				i += 2
				continue
			}
			if c < 0x20 {
				return 0, false
			}
			i++
		}
		return 0, false
	case '{', '[':
		depth := 0
		inStr := false
		for i < len(data) {
			c := data[i]
			if inStr {
				if c == '\\' {
					i += 2
					continue
				}
				if c == '"' {
					inStr = false
				}
				i++
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return 0, false
	default:
		start := i
		for i < len(data) {
			c := data[i]
			if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				break
			}
			i++
		}
		return i, i > start
	}
}

func TestR15CDPScanEquivalence(t *testing.T) {
	b64 := strings.Repeat("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", 512)
	raw := []byte(`{"id":99,"result":{"data":"` + b64 + `","note":"escaped \"quote\" and \\ slash"}}`)
	var want cdpMessage
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	got, err := unmarshalCDPMessage(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != want.ID || !bytes.Equal(got.Result, want.Result) {
		t.Fatalf("CDP message mismatch: id=%d/%d resultLen=%d/%d", got.ID, want.ID, len(got.Result), len(want.Result))
	}
}

func BenchmarkR15_ScanCDPLargeScreenshot_Before(b *testing.B) {
	b64 := strings.Repeat("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", 1024)
	val := []byte(`{"data":"` + b64 + `"}`)
	b.SetBytes(int64(len(val)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		end, ok := r15ScanCDPJSONValueBefore(val, 0)
		if !ok || end != len(val) {
			b.Fatal("scan failed")
		}
	}
}

func BenchmarkR15_ScanCDPLargeScreenshot_After(b *testing.B) {
	b64 := strings.Repeat("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", 1024)
	val := []byte(`{"data":"` + b64 + `"}`)
	b.SetBytes(int64(len(val)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		end, ok := scanCDPJSONValue(val, 0)
		if !ok || end != len(val) {
			b.Fatal("scan failed")
		}
	}
}
