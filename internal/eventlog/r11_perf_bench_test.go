package eventlog

import (
	"bytes"
	"testing"
)

func TestR11EntityPayloadCBOREquivalence(t *testing.T) {
	cases := []EntityPayload{
		{},
		{EntityID: "m1", OriginHost: "host-a", RootCommit: "ABCDEF01", Deleted: true, Data: []byte(`{"k":"v"}`)},
		{EntityID: "m2", Data: []byte("raw bytes")},
	}
	for _, tc := range cases {
		fast, err := EncodeEntityPayload(tc)
		if err != nil {
			t.Fatalf("EncodeEntityPayload: %v", err)
		}
		norm := EntityPayload{
			EntityID:   tc.EntityID,
			OriginHost: tc.OriginHost,
			RootCommit: toLowerTrimmedFast(tc.RootCommit),
			Deleted:    tc.Deleted,
			Data:       tc.Data,
		}
		ref, err := cborEncMode.Marshal(norm)
		if err != nil {
			t.Fatalf("ref marshal: %v", err)
		}
		if !bytes.Equal(fast, ref) {
			t.Fatalf("CBOR mismatch for %+v:\nfast: %x\nref:  %x", tc, fast, ref)
		}
		got, err := DecodeEntityPayload(fast)
		if err != nil {
			t.Fatalf("DecodeEntityPayload: %v", err)
		}
		if got.EntityID != norm.EntityID || got.OriginHost != norm.OriginHost || got.RootCommit != norm.RootCommit || got.Deleted != norm.Deleted || !bytes.Equal(got.Data, norm.Data) {
			t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, norm)
		}
	}
	// Legacy JSON payload compatibility
	legacy := []byte(`{"entityId":"e-9","originHost":"h1","deleted":true,"data":"aGVsbG8="}`)
	got, err := DecodeEntityPayload(legacy)
	if err != nil || got.EntityID != "e-9" || got.OriginHost != "h1" || !got.Deleted || string(got.Data) != "hello" {
		t.Fatalf("legacy JSON decode mismatch: %+v err=%v", got, err)
	}
}

func BenchmarkR11EncodeEntityPayload(b *testing.B) {
	p := EntityPayload{
		EntityID:   "msg_0195c1e29a1b70008000000000000001",
		OriginHost: "mac-mini.local",
		RootCommit: "abcdef0123456789abcdef0123456789abcdef01",
		Data:       []byte(`{"role":"assistant","text":"hello world from pebble eventlog projection"}`),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := EncodeEntityPayload(p)
		if err != nil || len(raw) == 0 {
			b.Fatalf("EncodeEntityPayload failed: %v", err)
		}
	}
}

func BenchmarkR11DecodeEntityPayload(b *testing.B) {
	p := EntityPayload{
		EntityID:   "msg_0195c1e29a1b70008000000000000001",
		OriginHost: "mac-mini.local",
		RootCommit: "abcdef0123456789abcdef0123456789abcdef01",
		Data:       []byte(`{"role":"assistant","text":"hello world from pebble eventlog projection"}`),
	}
	raw, err := EncodeEntityPayload(p)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := DecodeEntityPayload(raw)
		if err != nil || got.EntityID != p.EntityID {
			b.Fatalf("DecodeEntityPayload failed: %v %+v", err, got)
		}
	}
}
