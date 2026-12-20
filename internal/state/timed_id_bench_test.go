package state

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"testing"
	"time"
)

func TestTimedIDFormatParity(t *testing.T) {
	t.Parallel()
	randRe := regexp.MustCompile(`^(ses|rot)_[0-9]+_[0-9a-f]{6}$`)
	seqRe := regexp.MustCompile(`^(msg|run|tsk)_[0-9]+_[0-9]+_[0-9a-f]{8}$`)
	for _, id := range []string{newSessionID(), NewContextRotationID()} {
		if !randRe.MatchString(id) {
			t.Fatalf("unexpected rand ID format: %q", id)
		}
	}
	for _, id := range []string{formatTimedSeqID("msg_", 42), formatTimedSeqID("run_", 7), formatTimedSeqID("tsk_", 999)} {
		if !seqRe.MatchString(id) {
			t.Fatalf("unexpected seq ID format: %q", id)
		}
	}
}

var sinkTimedID string

func BenchmarkTimedRandID_BeforeSprintf(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		buf := make([]byte, 3)
		_, _ = rand.Read(buf)
		sinkTimedID = fmt.Sprintf("ses_%d_%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(buf))
	}
}

func BenchmarkTimedRandID_AfterStack(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkTimedID = formatTimedRandID("ses_")
	}
}

func BenchmarkTimedSeqID_BeforeSprintf(b *testing.B) {
	b.ReportAllocs()
	var n uint64
	for b.Loop() {
		n++
		sinkTimedID = fmt.Sprintf("msg_%d_%d_%s", time.Now().UTC().UnixMilli(), n, hex.EncodeToString(make([]byte, 4)))
	}
}

func BenchmarkTimedSeqID_AfterStack(b *testing.B) {
	b.ReportAllocs()
	var n uint64
	for b.Loop() {
		n++
		sinkTimedID = formatTimedSeqID("msg_", n)
	}
}
