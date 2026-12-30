package eventlog

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"
	"time"
)

const (
	reconcileHelloMagic        = "PBLN"
	reconcileProtoVersion      = byte(1)
	reconcileFlagGzip          = byte(0x01)
	reconcileCompressedMask    = uint32(1 << 31)
	reconcileCompressMinBytes  = 256
	reconcileHelloSize         = 4 + 1 + 3 + 32 + 8
	reconcileMaxFrameBytes     = 16 << 20
	reconcileMaxRounds         = 1024
	reconcileMaxRangesPerMsg   = 4096
	reconcileMaxIDListsPerMsg  = 4096
	DefaultRangeThreshold      = 64
	DefaultSplitFactor         = 8
	DefaultEventBatchSize      = 512
	DefaultCompressedBatchSize = 2048
)

var reconcileGzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

var (
	ErrInvalidReconcileFrame = errors.New("invalid reconcile protocol frame")
	ErrInvalidRange          = errors.New("invalid reconcile range bounds")
	ErrPeerMismatch          = errors.New("remote peer id mismatch")
	ErrReconcileMaxRounds    = errors.New("reconcile exceeded maximum rounds")
)

type ReconcileStats struct {
	Sent,
	Received,
	WireReceived,
	Suppressed,
	SkippedRanges,
	Rounds,
	IngestBatches int
	MinReceivedHLC HLC
	ReceivedEvents []Event
	// Passive is true when this reconciliation was initiated by a remote peer
	// on an inbound stream (handleEventSyncStream) rather than locally via SyncEventLog.
	Passive bool
	// Partial is true when some events were committed into eventlog.db before
	// Reconcile aborted (e.g. deadline exceeded or stream closed mid-flight).
	Partial bool
}
type RangeFingerprint struct {
	LowerKey      []byte   `cbor:"1,keyasint,omitempty"`
	UpperKey      []byte   `cbor:"2,keyasint,omitempty"`
	Count         uint64   `cbor:"3,keyasint"`
	Fingerprint16 [16]byte `cbor:"4,keyasint"`
}
type idListRange struct {
	LowerKey []byte     `cbor:"1,keyasint,omitempty"`
	UpperKey []byte     `cbor:"2,keyasint,omitempty"`
	IDs      [][32]byte `cbor:"3,keyasint,omitempty"`
}
type wireEvent struct {
	ID         [32]byte `cbor:"1,keyasint"`
	StreamID   string   `cbor:"2,keyasint"`
	HLCMs      int64    `cbor:"3,keyasint"`
	HLCSeq     uint32   `cbor:"4,keyasint"`
	AuthorPeer [32]byte `cbor:"5,keyasint"`
	Kind       string   `cbor:"6,keyasint"`
	Payload    []byte   `cbor:"7,keyasint"`
	Sig        []byte   `cbor:"8,keyasint"`
}

func toWireEvent(ev Event) wireEvent {
	payload := ev.Payload
	if payload == nil {
		payload = []byte{}
	}
	return wireEvent{ID: ev.ID, StreamID: ev.StreamID, HLCMs: ev.HLC.PhysicalMs, HLCSeq: ev.HLC.Logical, AuthorPeer: ev.AuthorPeer, Kind: ev.Kind, Payload: payload, Sig: ev.Sig}
}
func fromWireEvent(we wireEvent) Event {
	payload := we.Payload
	if payload == nil {
		payload = []byte{}
	}
	return Event{ID: we.ID, StreamID: we.StreamID, HLC: HLC{PhysicalMs: we.HLCMs, Logical: we.HLCSeq, Peer: we.AuthorPeer}, AuthorPeer: we.AuthorPeer, Kind: we.Kind, Payload: payload, Sig: we.Sig}
}

type reconcileMsg struct {
	Ranges     []RangeFingerprint `cbor:"1,keyasint,omitempty"`
	IDLists    []idListRange      `cbor:"2,keyasint,omitempty"`
	WantIDs    [][32]byte         `cbor:"3,keyasint,omitempty"`
	Events     []wireEvent        `cbor:"4,keyasint,omitempty"`
	MoreToSend bool               `cbor:"5,keyasint,omitempty"`
	Done       bool               `cbor:"6,keyasint,omitempty"`
}
type deadliner interface {
	SetDeadline(time.Time) error
}

func watchContextDeadline(ctx context.Context, rw io.ReadWriteCloser) func() {
	d, ok := rw.(deadliner)
	if !ok || ctx.Done() == nil {
		return func() {}
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-ctx.Done():
			_ = d.SetDeadline(time.Now())
		case <-done:
		}
	}()
	return func() {
		close(done)
		wg.Wait()
		if ctx.Err() == nil {
			_ = d.SetDeadline(time.Time{})
		}
	}
}
func writeFramedCBOR(w io.Writer, v any) error {
	return writeFramedCBORWithCompress(w, v, false)
}

const reconcileMaxPooledBufBytes = 1 << 20

var (
	reconcileFrameBufPool = sync.Pool{
		New: func() any {
			return bytes.NewBuffer(make([]byte, 0, 4096))
		},
	}
	reconcileReadBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 4096)
			return &b
		},
	}
)

func writeFramedCBORWithCompress(w io.Writer, v any, allowCompress bool) error {
	encBuf := reconcileFrameBufPool.Get().(*bytes.Buffer)
	encBuf.Reset()
	defer func() {
		if encBuf.Cap() <= reconcileMaxPooledBufBytes {
			reconcileFrameBufPool.Put(encBuf)
		}
	}()
	if !allowCompress {
		var hdr [4]byte
		encBuf.Write(hdr[:])
		if err := cborEncMode.NewEncoder(encBuf).Encode(v); err != nil {
			return fmt.Errorf("marshal reconcile frame: %w", err)
		}
		rawLen := encBuf.Len() - 4
		if rawLen > reconcileMaxFrameBytes {
			return fmt.Errorf("%w: outgoing frame size %d exceeds limit %d", ErrInvalidReconcileFrame, rawLen, reconcileMaxFrameBytes)
		}
		out := encBuf.Bytes()
		binary.BigEndian.PutUint32(out[:4], uint32(rawLen))
		_, err := w.Write(out)
		return err
	}
	if err := cborEncMode.NewEncoder(encBuf).Encode(v); err != nil {
		return fmt.Errorf("marshal reconcile frame: %w", err)
	}
	raw := encBuf.Bytes()
	if len(raw) > reconcileMaxFrameBytes {
		return fmt.Errorf("%w: outgoing frame size %d exceeds limit %d", ErrInvalidReconcileFrame, len(raw), reconcileMaxFrameBytes)
	}
	frameBuf := reconcileFrameBufPool.Get().(*bytes.Buffer)
	frameBuf.Reset()
	defer func() {
		if frameBuf.Cap() <= reconcileMaxPooledBufBytes {
			reconcileFrameBufPool.Put(frameBuf)
		}
	}()
	var hdr [4]byte
	frameBuf.Write(hdr[:])
	if len(raw) >= reconcileCompressMinBytes {
		gz := reconcileGzipWriterPool.Get().(*gzip.Writer)
		gz.Reset(frameBuf)
		_, werr := gz.Write(raw)
		cerr := gz.Close()
		gz.Reset(io.Discard)
		reconcileGzipWriterPool.Put(gz)
		compLen := frameBuf.Len() - 4
		if werr == nil && cerr == nil && compLen > 0 && compLen < len(raw) {
			out := frameBuf.Bytes()
			binary.BigEndian.PutUint32(out[:4], uint32(compLen)|reconcileCompressedMask)
			_, err := w.Write(out)
			return err
		}
		frameBuf.Truncate(4)
	}
	frameBuf.Write(raw)
	out := frameBuf.Bytes()
	binary.BigEndian.PutUint32(out[:4], uint32(len(raw)))
	_, err := w.Write(out)
	return err
}
func readFramedCBOR(r io.Reader, dst any) error {
	return readFramedCBORWithCompress(r, dst, false)
}

var reconcileGzipReaderPool sync.Pool

func readFramedCBORWithCompress(r io.Reader, dst any, allowCompress bool) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	rawLen := binary.BigEndian.Uint32(hdr[:])
	compressed := (rawLen & reconcileCompressedMask) != 0
	n := rawLen &^ reconcileCompressedMask
	if compressed && !allowCompress {
		return fmt.Errorf("%w: unexpected compressed frame", ErrInvalidReconcileFrame)
	}
	if n == 0 || n > reconcileMaxFrameBytes {
		return fmt.Errorf("%w: invalid frame size %d", ErrInvalidReconcileFrame, n)
	}
	bufPtr := reconcileReadBufPool.Get().(*[]byte)
	buf := *bufPtr
	if cap(buf) < int(n) {
		buf = make([]byte, n)
	} else {
		buf = buf[:n]
	}
	defer func() {
		if cap(buf) <= reconcileMaxPooledBufBytes {
			*bufPtr = buf[:0]
			reconcileReadBufPool.Put(bufPtr)
		}
	}()
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	payload := buf
	if compressed {
		br := bytes.NewReader(buf)
		var gz *gzip.Reader
		var err error
		if pooled := reconcileGzipReaderPool.Get(); pooled != nil {
			gz = pooled.(*gzip.Reader)
			err = gz.Reset(br)
		} else {
			gz, err = gzip.NewReader(br)
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidReconcileFrame, err)
		}
		decompBuf := reconcileFrameBufPool.Get().(*bytes.Buffer)
		decompBuf.Reset()
		defer func() {
			if decompBuf.Cap() <= reconcileMaxPooledBufBytes {
				reconcileFrameBufPool.Put(decompBuf)
			}
		}()
		_, rerr := io.Copy(decompBuf, io.LimitReader(gz, reconcileMaxFrameBytes+1))
		cerr := gz.Close()
		reconcileGzipReaderPool.Put(gz)
		if rerr != nil {
			return fmt.Errorf("%w: %v", ErrInvalidReconcileFrame, rerr)
		}
		if cerr != nil {
			return fmt.Errorf("%w: %v", ErrInvalidReconcileFrame, cerr)
		}
		if decompBuf.Len() > reconcileMaxFrameBytes {
			return fmt.Errorf("%w: decompressed frame exceeds limit %d", ErrInvalidReconcileFrame, reconcileMaxFrameBytes)
		}
		payload = decompBuf.Bytes()
	}
	if err := cborDecMode.Unmarshal(payload, dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidReconcileFrame, err)
	}
	return nil
}
func validateRangeBounds(lower, upper []byte) error {
	if len(lower) != 0 && len(lower) != 32 {
		return fmt.Errorf("%w: lower key length %d", ErrInvalidRange, len(lower))
	}
	if len(upper) != 0 && len(upper) != 32 {
		return fmt.Errorf("%w: upper key length %d", ErrInvalidRange, len(upper))
	}
	if len(lower) == 32 && len(upper) == 32 && bytes.Compare(lower, upper) >= 0 {
		return fmt.Errorf("%w: lower key >= upper key", ErrInvalidRange)
	}
	return nil
}
func cloneBound(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}
func computeFingerprint16(ids [][32]byte) [16]byte {
	var lo, hi uint64
	for i := range ids {
		lo ^= binary.LittleEndian.Uint64(ids[i][0:8])
		hi ^= binary.LittleEndian.Uint64(ids[i][8:16])
	}
	var fp [16]byte
	binary.LittleEndian.PutUint64(fp[0:8], lo)
	binary.LittleEndian.PutUint64(fp[8:16], hi)
	return fp
}
func (l *Log) queryEventIDsInRange(ctx context.Context, lower, upper []byte) (*sql.Rows, error) {
	switch {
	case len(lower) == 0 && len(upper) == 0:
		return l.reader().QueryContext(ctx, `SELECT event_id FROM events ORDER BY event_id ASC`)
	case len(lower) == 32 && len(upper) == 0:
		return l.reader().QueryContext(ctx, `SELECT event_id FROM events WHERE event_id >= ? ORDER BY event_id ASC`, lower)
	case len(lower) == 0 && len(upper) == 32:
		return l.reader().QueryContext(ctx, `SELECT event_id FROM events WHERE event_id < ? ORDER BY event_id ASC`, upper)
	default:
		return l.reader().QueryContext(ctx, `SELECT event_id FROM events WHERE event_id >= ? AND event_id < ? ORDER BY event_id ASC`, lower, upper)
	}
}
func (l *Log) listIDsInRange(ctx context.Context, lower, upper []byte) ([][32]byte, error) {
	if err := validateRangeBounds(lower, upper); err != nil {
		return nil, err
	}
	if ids, ok := l.idIdx.listInRange(lower, upper); ok {
		return ids, nil
	}
	rows, err := l.queryEventIDsInRange(ctx, lower, upper)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids [][32]byte
	var raw sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if len(raw) != 32 {
			return nil, fmt.Errorf("corrupt event_id length: %d", len(raw))
		}
		var id [32]byte
		copy(id[:], raw)
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (l *Log) ComputeRangeFingerprint(ctx context.Context, lower, upper []byte) (RangeFingerprint, error) {
	if err := l.ensureOpen(); err != nil {
		return RangeFingerprint{}, err
	}
	if err := validateRangeBounds(lower, upper); err != nil {
		return RangeFingerprint{}, err
	}
	if cnt, fp, ok := l.idIdx.rangeFingerprint(lower, upper); ok {
		return RangeFingerprint{LowerKey: cloneBound(lower), UpperKey: cloneBound(upper), Count: cnt, Fingerprint16: fp}, nil
	}
	rows, err := l.queryEventIDsInRange(ctx, lower, upper)
	if err != nil {
		return RangeFingerprint{}, err
	}
	defer rows.Close()
	var (
		fp    [16]byte
		count uint64
		raw   sql.RawBytes
	)
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return RangeFingerprint{}, err
		}
		if len(raw) != 32 {
			return RangeFingerprint{}, fmt.Errorf("corrupt event_id length: %d", len(raw))
		}
		for j := 0; j < 16; j++ {
			fp[j] ^= raw[j]
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return RangeFingerprint{}, err
	}
	return RangeFingerprint{LowerKey: cloneBound(lower), UpperKey: cloneBound(upper), Count: count, Fingerprint16: fp}, nil
}
func splitRangeFingerprints(lower, upper []byte, ids [][32]byte, factor int) []RangeFingerprint {
	n := len(ids)
	if factor < 2 {
		factor = 2
	}
	if n < factor {
		factor = n
	}
	out := make([]RangeFingerprint, 0, factor)
	curLower := cloneBound(lower)
	startIdx := 0
	for b := 0; b < factor; b++ {
		var endIdx int
		var nextUpper []byte
		if b == factor-1 {
			endIdx = n
			nextUpper = cloneBound(upper)
		} else {
			if endIdx = (n * (b + 1)) / factor; endIdx <= startIdx {
				endIdx = startIdx + 1
			}
			if endIdx >= n {
				endIdx = n
				nextUpper = cloneBound(upper)
			} else {
				nextUpper = cloneBound(ids[endIdx][:])
			}
		}
		slice := ids[startIdx:endIdx]
		if out = append(out, RangeFingerprint{LowerKey: curLower, UpperKey: nextUpper, Count: uint64(len(slice)), Fingerprint16: computeFingerprint16(slice)}); endIdx >= n {
			break
		}
		curLower = nextUpper
		startIdx = endIdx
	}
	return out
}
func (l *Log) reconcileHandshake(rw io.ReadWriteCloser, expectedRemote [32]byte) (initiator bool, remotePeer [32]byte, compress bool, err error) {
	var localHello [reconcileHelloSize]byte
	copy(localHello[0:4], reconcileHelloMagic)
	localHello[4] = reconcileProtoVersion
	localHello[5] = reconcileFlagGzip
	copy(localHello[8:40], l.peerID[:])
	if _, err := rand.Read(localHello[40:48]); err != nil {
		return false, [32]byte{}, false, fmt.Errorf("generate reconcile nonce: %w", err)
	}
	writeErrCh := make(chan error, 1)
	go func() {
		_, werr := rw.Write(localHello[:])
		writeErrCh <- werr
	}()
	var remoteHello [reconcileHelloSize]byte
	if _, rerr := io.ReadFull(rw, remoteHello[:]); rerr != nil {
		if d, ok := rw.(deadliner); ok {
			_ = d.SetDeadline(time.Now())
		}
		<-writeErrCh
		return false, [32]byte{}, false, fmt.Errorf("read reconcile hello: %w", rerr)
	}
	if werr := <-writeErrCh; werr != nil {
		return false, [32]byte{}, false, fmt.Errorf("write reconcile hello: %w", werr)
	}
	if string(remoteHello[0:4]) != reconcileHelloMagic || remoteHello[4] != reconcileProtoVersion {
		return false, [32]byte{}, false, fmt.Errorf("%w: invalid reconcile hello header", ErrInvalidReconcileFrame)
	}
	copy(remotePeer[:], remoteHello[8:40])
	if expectedRemote != [32]byte{} && remotePeer != expectedRemote {
		return false, [32]byte{}, false, fmt.Errorf("%w: got %x, expected %x", ErrPeerMismatch, remotePeer[:4], expectedRemote[:4])
	}
	cmp := bytes.Compare(l.peerID[:], remotePeer[:])
	if cmp == 0 {
		cmp = bytes.Compare(localHello[40:48], remoteHello[40:48])
	}
	return cmp < 0, remotePeer, (remoteHello[5] & reconcileFlagGzip) != 0, nil
}

type reconcileSession struct {
	log        *Log
	remotePeer [32]byte
	supIdx     *idIndex
	threshold,
	splitFactor,
	batchSize int
	pendingSendQueue [][32]byte
	queuedOrSent,
	requestedWant map[[32]byte]struct{}
	addedSuppressed map[[32]byte]struct{}
	pendingPersist  [][32]byte
	evictSuppressed [][32]byte
	evictSeen       map[[32]byte]struct{}
	stats           ReconcileStats
}

func (s *reconcileSession) hasActiveSuppressed() bool {
	return s.supIdx != nil && s.supIdx.len() > 0
}
func (s *reconcileSession) supIDsInRange(lower, upper []byte) [][32]byte {
	if !s.hasActiveSuppressed() {
		return nil
	}
	ids, _ := s.supIdx.listInRange(lower, upper)
	return ids
}
func (s *reconcileSession) effectiveRangeFingerprint(ctx context.Context, lower, upper []byte) (RangeFingerprint, error) {
	if !s.hasActiveSuppressed() {
		return s.log.ComputeRangeFingerprint(ctx, lower, upper)
	}
	if err := s.log.ensureOpen(); err != nil {
		return RangeFingerprint{}, err
	}
	if err := validateRangeBounds(lower, upper); err != nil {
		return RangeFingerprint{}, err
	}
	if cnt, fp, ok := combinedRangeFingerprint(&s.log.idIdx, s.supIdx, lower, upper); ok {
		return RangeFingerprint{LowerKey: cloneBound(lower), UpperKey: cloneBound(upper), Count: cnt, Fingerprint16: fp}, nil
	}
	base, err := s.log.ComputeRangeFingerprint(ctx, lower, upper)
	if err != nil {
		return RangeFingerprint{}, err
	}
	if c2, fp2, ok := s.supIdx.rangeFingerprint(lower, upper); ok && c2 > 0 {
		base.Count += c2
		base.Fingerprint16 = xorFP16(base.Fingerprint16, fp2)
	}
	return base, nil
}
func (s *reconcileSession) markAddSuppressed(id [32]byte) {
	if s.remotePeer == [32]byte{} {
		return
	}
	if s.addedSuppressed == nil {
		s.addedSuppressed = make(map[[32]byte]struct{})
	}
	if _, exists := s.addedSuppressed[id]; exists {
		return
	}
	s.addedSuppressed[id] = struct{}{}
	s.pendingPersist = append(s.pendingPersist, id)
}
func (s *reconcileSession) markEvictSuppressed(id [32]byte) {
	if s.remotePeer == [32]byte{} {
		return
	}
	if s.evictSeen == nil {
		s.evictSeen = make(map[[32]byte]struct{})
	}
	if _, exists := s.evictSeen[id]; exists {
		return
	}
	s.evictSeen[id] = struct{}{}
	s.evictSuppressed = append(s.evictSuppressed, id)
}
func (s *reconcileSession) flushSuppressed(ctx context.Context, finalize bool) {
	if s.log == nil || s.remotePeer == [32]byte{} || s.log.closedAtomic.Load() {
		return
	}
	if !finalize && len(s.pendingPersist) < suppressedPersistThreshold {
		return
	}
	persistCtx := ctx
	var cancel context.CancelFunc
	if persistCtx == nil || persistCtx.Err() != nil {
		persistCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	if len(s.pendingPersist) > 0 {
		s.log.recordPeerSuppressed(persistCtx, s.remotePeer, s.pendingPersist)
		s.pendingPersist = s.pendingPersist[:0]
	}
	if finalize && len(s.evictSuppressed) > 0 {
		s.log.evictPeerSuppressed(persistCtx, s.remotePeer, s.evictSuppressed)
		s.evictSuppressed = s.evictSuppressed[:0]
	}
}

func (s *reconcileSession) enqueueSend(id [32]byte) {
	if _, exists := s.queuedOrSent[id]; exists {
		return
	}
	s.queuedOrSent[id] = struct{}{}
	s.pendingSendQueue = append(s.pendingSendQueue, id)
}
func (s *reconcileSession) drainSendBatch(ctx context.Context) ([]wireEvent, error) {
	if len(s.pendingSendQueue) == 0 {
		return nil, nil
	}
	n := len(s.pendingSendQueue)
	if n > s.batchSize {
		n = s.batchSize
	}
	batchIDs := s.pendingSendQueue[:n]
	s.pendingSendQueue = s.pendingSendQueue[n:]
	fetched, err := s.log.GetEventsBatch(ctx, batchIDs)
	if err != nil {
		return nil, err
	}
	events := make([]wireEvent, 0, len(fetched))
	for _, ev := range fetched {
		events = append(events, toWireEvent(ev))
		s.stats.Sent++
	}
	return events, nil
}
func (s *reconcileSession) processIncoming(ctx context.Context, in reconcileMsg) (reconcileMsg, bool, error) {
	if len(in.Ranges) > reconcileMaxRangesPerMsg || len(in.IDLists) > reconcileMaxIDListsPerMsg {
		return reconcileMsg{}, false, fmt.Errorf("%w: too many ranges (%d) or id lists (%d)", ErrInvalidReconcileFrame, len(in.Ranges), len(in.IDLists))
	}
	if len(in.Events) > 0 {
		batch := make([]Event, len(in.Events))
		for i, we := range in.Events {
			batch[i] = fromWireEvent(we)
		}
		newlyInserted, suppressedIDs, err := s.log.appendBatchReturningDetailed(ctx, batch)
		if err != nil {
			return reconcileMsg{}, false, fmt.Errorf("ingest event batch: %w", err)
		}
		if len(newlyInserted) > 0 {
			s.stats.IngestBatches++
		}
		s.stats.WireReceived += len(in.Events)
		s.stats.Received += len(newlyInserted)
		s.stats.Suppressed += len(suppressedIDs)
		s.stats.ReceivedEvents = append(s.stats.ReceivedEvents, newlyInserted...)
		for _, ev := range newlyInserted {
			if s.stats.MinReceivedHLC.IsZero() || ev.HLC.Compare(s.stats.MinReceivedHLC) < 0 {
				s.stats.MinReceivedHLC = ev.HLC
			}
		}
		if len(suppressedIDs) > 0 {
			for _, id := range suppressedIDs {
				s.markAddSuppressed(id)
			}
			s.flushSuppressed(ctx, false)
		}
	}
	var out reconcileMsg
	for _, wantID := range in.WantIDs {
		if s.hasActiveSuppressed() {
			if supHas, ready := s.supIdx.contains(wantID); ready && supHas {
				if liveHas, liveReady := s.log.idIdx.contains(wantID); !liveReady || !liveHas {
					// Remote peer explicitly requested an ID we only tracked as
					// suppressed for it, proving it has since compacted/dropped it.
					s.markEvictSuppressed(wantID)
					continue
				}
			}
		}
		s.enqueueSend(wantID)
	}
	for _, idl := range in.IDLists {
		if err := validateRangeBounds(idl.LowerKey, idl.UpperKey); err != nil {
			return reconcileMsg{}, false, err
		}
		localIDs, err := s.log.listIDsInRange(ctx, idl.LowerKey, idl.UpperKey)
		if err != nil {
			return reconcileMsg{}, false, err
		}
		supIDs := s.supIDsInRange(idl.LowerKey, idl.UpperKey)
		if len(supIDs) == 0 && len(s.addedSuppressed) == 0 {
			if idsSortedAsc(idl.IDs) {
				i, j := 0, 0
				for i < len(localIDs) && j < len(idl.IDs) {
					c := bytes.Compare(localIDs[i][:], idl.IDs[j][:])
					switch {
					case c < 0:
						s.enqueueSend(localIDs[i])
						i++
					case c > 0:
						id := idl.IDs[j]
						if _, alreadyWanted := s.requestedWant[id]; !alreadyWanted {
							s.requestedWant[id] = struct{}{}
							out.WantIDs = append(out.WantIDs, id)
						}
						j++
					default:
						i++
						j++
					}
				}
				for ; i < len(localIDs); i++ {
					s.enqueueSend(localIDs[i])
				}
				for ; j < len(idl.IDs); j++ {
					id := idl.IDs[j]
					if _, alreadyWanted := s.requestedWant[id]; !alreadyWanted {
						s.requestedWant[id] = struct{}{}
						out.WantIDs = append(out.WantIDs, id)
					}
				}
				continue
			}
			localSet := make(map[[32]byte]struct{}, len(localIDs))
			for _, id := range localIDs {
				localSet[id] = struct{}{}
			}
			peerSet := make(map[[32]byte]struct{}, len(idl.IDs))
			for _, id := range idl.IDs {
				peerSet[id] = struct{}{}
				if _, have := localSet[id]; !have {
					if _, alreadyWanted := s.requestedWant[id]; !alreadyWanted {
						s.requestedWant[id] = struct{}{}
						out.WantIDs = append(out.WantIDs, id)
					}
				}
			}
			for _, id := range localIDs {
				if _, peerHas := peerSet[id]; !peerHas {
					s.enqueueSend(id)
				}
			}
			continue
		}
		liveSet := make(map[[32]byte]struct{}, len(localIDs))
		for _, id := range localIDs {
			liveSet[id] = struct{}{}
		}
		supSet := make(map[[32]byte]struct{}, len(supIDs))
		for _, id := range supIDs {
			supSet[id] = struct{}{}
		}
		peerSet := make(map[[32]byte]struct{}, len(idl.IDs))
		for _, id := range idl.IDs {
			peerSet[id] = struct{}{}
			if _, haveLive := liveSet[id]; haveLive {
				continue
			}
			if _, haveSup := supSet[id]; haveSup {
				continue
			}
			if _, addedSup := s.addedSuppressed[id]; addedSup {
				continue
			}
			if _, alreadyWanted := s.requestedWant[id]; !alreadyWanted {
				s.requestedWant[id] = struct{}{}
				out.WantIDs = append(out.WantIDs, id)
			}
		}
		for _, id := range localIDs {
			if _, peerHas := peerSet[id]; !peerHas {
				s.enqueueSend(id)
			}
		}
		for _, id := range supIDs {
			if _, peerHas := peerSet[id]; !peerHas {
				// Remote peer's complete leaf ID list no longer contains this
				// suppressed ID; self-heal by evicting it.
				s.markEvictSuppressed(id)
			}
		}
	}
	for _, r := range in.Ranges {
		if err := validateRangeBounds(r.LowerKey, r.UpperKey); err != nil {
			return reconcileMsg{}, false, err
		}
		localFPRes, err := s.effectiveRangeFingerprint(ctx, r.LowerKey, r.UpperKey)
		if err != nil {
			return reconcileMsg{}, false, err
		}
		if localFPRes.Count == r.Count && localFPRes.Fingerprint16 == r.Fingerprint16 {
			s.stats.SkippedRanges++
			continue
		}
		if r.Count == 0 && localFPRes.Count > 0 {
			localIDs, err := s.log.listIDsInRange(ctx, r.LowerKey, r.UpperKey)
			if err != nil {
				return reconcileMsg{}, false, err
			}
			for _, id := range localIDs {
				s.enqueueSend(id)
			}
			for _, id := range s.supIDsInRange(r.LowerKey, r.UpperKey) {
				s.markEvictSuppressed(id)
			}
			continue
		}
		if cnt, ids, ranges, ok := combinedSplitOrListRange(&s.log.idIdx, s.supIdx, r.LowerKey, r.UpperKey, s.threshold, s.splitFactor); ok {
			if cnt <= uint64(s.threshold) {
				out.IDLists = append(out.IDLists, idListRange{LowerKey: cloneBound(r.LowerKey), UpperKey: cloneBound(r.UpperKey), IDs: ids})
			} else {
				out.Ranges = append(out.Ranges, ranges...)
			}
			continue
		}
		localIDs, err := s.log.listIDsInRange(ctx, r.LowerKey, r.UpperKey)
		if err != nil {
			return reconcileMsg{}, false, err
		}
		if supIDs := s.supIDsInRange(r.LowerKey, r.UpperKey); len(supIDs) > 0 {
			localIDs = mergeSortedUniqueIDs(localIDs, supIDs)
		}
		if len(localIDs) <= s.threshold {
			out.IDLists = append(out.IDLists, idListRange{LowerKey: cloneBound(r.LowerKey), UpperKey: cloneBound(r.UpperKey), IDs: localIDs})
			continue
		}
		out.Ranges = append(out.Ranges, splitRangeFingerprints(r.LowerKey, r.UpperKey, localIDs, s.splitFactor)...)
	}
	eventsBatch, err := s.drainSendBatch(ctx)
	if err != nil {
		return reconcileMsg{}, false, err
	}
	out.Events = eventsBatch
	out.MoreToSend = len(s.pendingSendQueue) > 0
	localHasWork := len(out.Ranges) > 0 || len(out.IDLists) > 0 || len(out.WantIDs) > 0 || len(out.Events) > 0 || out.MoreToSend
	if in.Done && !localHasWork {
		return reconcileMsg{}, true, nil
	}
	if !localHasWork && !in.MoreToSend {
		out.Done = true
		return out, true, nil
	}
	return out, false, nil
}
func idsSortedAsc(ids [][32]byte) bool {
	for i := 1; i < len(ids); i++ {
		if bytes.Compare(ids[i-1][:], ids[i][:]) > 0 {
			return false
		}
	}
	return true
}
func (l *Log) Reconcile(ctx context.Context, rw io.ReadWriteCloser, remotePeer [32]byte) (ReconcileStats, error) {
	if err := l.ensureOpen(); err != nil {
		return ReconcileStats{}, err
	}
	if rw == nil {
		return ReconcileStats{}, errors.New("reconcile stream is nil")
	}
	if err := ctx.Err(); err != nil {
		return ReconcileStats{}, err
	}
	stopWatch := watchContextDeadline(ctx, rw)
	defer stopWatch()
	initiator, actualRemotePeer, compress, err := l.reconcileHandshake(rw, remotePeer)
	if err != nil {
		if ctx.Err() != nil {
			return ReconcileStats{}, ctx.Err()
		}
		return ReconcileStats{}, err
	}
	br := bufio.NewReaderSize(rw, 64*1024)
	batchSize := DefaultEventBatchSize
	if compress {
		batchSize = DefaultCompressedBatchSize
	}
	supIdx := l.loadPeerSuppressed(ctx, actualRemotePeer)
	sess := &reconcileSession{
		log:           l,
		remotePeer:    actualRemotePeer,
		supIdx:        supIdx,
		threshold:     DefaultRangeThreshold,
		splitFactor:   DefaultSplitFactor,
		batchSize:     batchSize,
		queuedOrSent:  make(map[[32]byte]struct{}),
		requestedWant: make(map[[32]byte]struct{}),
	}
	defer func() {
		sess.flushSuppressed(ctx, true)
		if sess.stats.Suppressed > 0 {
			log.Printf("[eventlog] reconcile peer=%x suppressed=%d wireReceived=%d received=%d sent=%d rounds=%d",
				actualRemotePeer[:6], sess.stats.Suppressed, sess.stats.WireReceived, sess.stats.Received, sess.stats.Sent, sess.stats.Rounds)
		}
	}()
	if initiator {
		rootFP, err := sess.effectiveRangeFingerprint(ctx, nil, nil)
		if err != nil {
			return sess.stats, err
		}
		var first reconcileMsg
		if rootFP.Count <= uint64(sess.threshold) {
			allIDs, err := l.listIDsInRange(ctx, nil, nil)
			if err != nil {
				return sess.stats, err
			}
			if supIDs := sess.supIDsInRange(nil, nil); len(supIDs) > 0 {
				allIDs = mergeSortedUniqueIDs(allIDs, supIDs)
			}
			first.IDLists = []idListRange{{IDs: allIDs}}
		} else {
			first.Ranges = []RangeFingerprint{{Count: rootFP.Count, Fingerprint16: rootFP.Fingerprint16}}
		}
		sess.stats.Rounds++
		if err := writeFramedCBORWithCompress(rw, first, compress); err != nil {
			if ctx.Err() != nil {
				return sess.stats, ctx.Err()
			}
			return sess.stats, fmt.Errorf("send initial reconcile message: %w", err)
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return sess.stats, err
		}
		if sess.stats.Rounds >= reconcileMaxRounds {
			return sess.stats, ErrReconcileMaxRounds
		}
		var in reconcileMsg
		if err := readFramedCBORWithCompress(br, &in, compress); err != nil {
			if ctx.Err() != nil {
				return sess.stats, ctx.Err()
			}
			return sess.stats, fmt.Errorf("read reconcile message: %w", err)
		}
		out, finished, err := sess.processIncoming(ctx, in)
		if err != nil {
			return sess.stats, err
		}
		if in.Done && finished && !out.Done {
			return sess.stats, nil
		}
		if finished {
			// Flush suppressed updates before writing the final Done frame so
			// an immediate back-to-back sync from the peer observes the updated
			// suppressed index without racing the deferred flush.
			sess.flushSuppressed(ctx, true)
		}
		sess.stats.Rounds++
		if err := writeFramedCBORWithCompress(rw, out, compress); err != nil {
			if ctx.Err() != nil {
				return sess.stats, ctx.Err()
			}
			return sess.stats, fmt.Errorf("write reconcile message: %w", err)
		}
		if finished {
			return sess.stats, nil
		}
	}
}
