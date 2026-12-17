package cachewindow

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
)

const ProbeFollowUpPrompt = "Confirm with exactly: OK. Do not call any tools."
const probeInstruction, probeRecordCount = "Do not call any tools. Reply with exactly: OK", 78

var probeServices, probeRegions, probeStates = []string{"gateway", "scheduler", "indexer", "coordinator", "dispatcher", "collector", "validator", "aggregator", "replicator", "router", "broker", "catalog", "registry", "telemetry", "checkpoint", "snapshot", "compactor", "resolver", "planner", "executor", "ledger", "auditor", "balancer", "watcher"}, []string{"us-west-2", "us-east-1", "eu-central-1", "eu-west-1", "ap-northeast-1", "ap-southeast-1", "ca-central-1", "sa-east-1"}, []string{"verified", "synced", "staged", "archived", "mirrored", "drained", "primed", "sealed", "quiesced", "rebalanced", "indexed", "committed"}
var probeTopics = []string{"prefix-boundary", "shard-epoch", "lease-renewal", "journal-segment", "wal-horizon", "merkle-root", "bloom-filter", "ring-topology", "quota-bucket", "manifest-digest", "frame-sequence", "slot-allocation", "cursor-offset", "replica-quorum", "batch-watermark", "cache-partition"}

func BuildProbePrompt(nonce string) string {
	zzIf(strings.TrimSpace(nonce) == "", func() { nonce = "default-nonce" })
	var b strings.Builder
	b.Grow(15000)
	b.WriteString("Prompt Cache Calibration Reference\nNonce: ")
	b.WriteString(nonce)
	b.WriteString("\nInstruction: ")
	b.WriteString(probeInstruction)
	b.WriteString("\n\nReference Manifest (read-only calibration payload):\n")

	// Reuse one SHA-256 hasher, input buffer, hex buffer, and integer scratch buffer across all 78 records.
	h := sha256.New()
	inBuf := make([]byte, len(nonce)+1+9)
	copy(inBuf, nonce)
	inBuf[len(nonce)] = 0
	idxOff := len(nonce) + 1
	var sum [32]byte
	var hexBuf [16]byte
	var numBuf [24]byte

	for i := 0; i < probeRecordCount; i++ {
		binary.BigEndian.PutUint64(inBuf[idxOff:idxOff+8], uint64(i))
		inBuf[idxOff+8] = 0
		h.Reset()
		_, _ = h.Write(inBuf)
		h.Sum(sum[:0])

		svc := probeServices[int(sum[0])%len(probeServices)]
		region := probeRegions[int(sum[1])%len(probeRegions)]
		state := probeStates[int(sum[2])%len(probeStates)]
		topic := probeTopics[int(sum[3])%len(probeTopics)]
		secondary := probeServices[int(sum[4])%len(probeServices)]
		altTopic := probeTopics[int(sum[5])%len(probeTopics)]
		epoch := binary.BigEndian.Uint32(sum[6:10]) % 900000
		latencyMs := 10 + (binary.BigEndian.Uint16(sum[10:12]) % 4800)
		shardID := binary.BigEndian.Uint16(sum[12:14]) % 4096
		bytesCount := 4096 + (binary.BigEndian.Uint32(sum[14:18]) % 9500000)
		hex.Encode(hexBuf[:], sum[18:26])

		b.WriteString("[rec-")
		writeZeroPaddedUint(&b, uint64(i), 3, numBuf[:0])
		b.WriteString("] service=")
		b.WriteString(svc)
		b.WriteByte('.')
		b.WriteString(topic)
		b.WriteString(" peer=")
		b.WriteString(secondary)
		b.WriteString(" region=")
		b.WriteString(region)
		b.WriteString(" state=")
		b.WriteString(state)
		b.WriteString(" topic=")
		b.WriteString(topic)
		b.WriteByte('/')
		b.WriteString(altTopic)
		b.WriteString(" shard=")
		writeZeroPaddedUint(&b, uint64(shardID), 4, numBuf[:0])
		b.WriteString(" epoch=")
		writeZeroPaddedUint(&b, uint64(epoch), 6, numBuf[:0])
		b.WriteString(" latency_ms=")
		b.Write(strconv.AppendUint(numBuf[:0], uint64(latencyMs), 10))
		b.WriteString(" bytes=")
		b.Write(strconv.AppendUint(numBuf[:0], uint64(bytesCount), 10))
		b.WriteString(" digest=")
		b.Write(hexBuf[:])
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	b.WriteString(probeInstruction)
	b.WriteByte('\n')
	return b.String()
}

func writeZeroPaddedUint(b *strings.Builder, v uint64, width int, scratch []byte) {
	digits := strconv.AppendUint(scratch[:0], v, 10)
	for pad := width - len(digits); pad > 0; pad-- {
		b.WriteByte('0')
	}
	b.Write(digits)
}
