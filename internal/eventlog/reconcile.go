package eventlog

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	reconcileHelloMagic       = "PBLN"
	reconcileProtoVersion     = byte(1)
	reconcileHelloSize        = 4 + 1 + 3 + 32 + 8 // magic(4) + ver(1) + reserved(3) + peerID(32) + nonce(8)
	reconcileMaxFrameBytes    = 16 << 20           // 16 MiB per CBOR frame
	reconcileMaxRounds        = 1024
	reconcileMaxRangesPerMsg  = 4096
	reconcileMaxIDListsPerMsg = 4096

	// DefaultRangeThreshold is the maximum range cardinality exchanged directly
	// as a raw event_id list instead of splitting further.
	DefaultRangeThreshold = 64

	// DefaultSplitFactor is the branching factor when subdividing mismatched ranges.
	DefaultSplitFactor = 8

	// DefaultEventBatchSize caps how many signed events are sent per round frame.
	DefaultEventBatchSize = 512
)

var (
	// ErrInvalidReconcileFrame indicates a malformed or oversized reconciliation frame.
	ErrInvalidReconcileFrame = errors.New("invalid reconcile protocol frame")

	// ErrInvalidRange indicates malformed or inverted range bounds.
	ErrInvalidRange = errors.New("invalid reconcile range bounds")

	// ErrPeerMismatch indicates the remote handshake peer ID did not match the expected peer ID.
	ErrPeerMismatch = errors.New("remote peer id mismatch")

	// ErrReconcileMaxRounds indicates reconciliation exceeded the safety round limit.
	ErrReconcileMaxRounds = errors.New("reconcile exceeded maximum rounds")
)

// ReconcileStats summarizes a completed Negentropy set reconciliation session.
type ReconcileStats struct {
	Sent           int
	Received       int
	SkippedRanges  int
	Rounds         int
	MinReceivedHLC HLC
	ReceivedEvents []Event
}

// RangeFingerprint represents a half-open key range [LowerKey, UpperKey) over
// 32-byte event IDs, summarized by cardinality and a 16-byte XOR fingerprint
// of event_id[:16]. Empty LowerKey denotes -inf; empty UpperKey denotes +inf.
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
	return wireEvent{
		ID:         ev.ID,
		StreamID:   ev.StreamID,
		HLCMs:      ev.HLC.PhysicalMs,
		HLCSeq:     ev.HLC.Logical,
		AuthorPeer: ev.AuthorPeer,
		Kind:       ev.Kind,
		Payload:    payload,
		Sig:        ev.Sig,
	}
}

func fromWireEvent(we wireEvent) Event {
	payload := we.Payload
	if payload == nil {
		payload = []byte{}
	}
	return Event{
		ID:       we.ID,
		StreamID: we.StreamID,
		HLC: HLC{
			PhysicalMs: we.HLCMs,
			Logical:    we.HLCSeq,
			Peer:       we.AuthorPeer,
		},
		AuthorPeer: we.AuthorPeer,
		Kind:       we.Kind,
		Payload:    payload,
		Sig:        we.Sig,
	}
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
	raw, err := cborEncMode.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal reconcile frame: %w", err)
	}
	if len(raw) > reconcileMaxFrameBytes {
		return fmt.Errorf("%w: outgoing frame size %d exceeds limit %d", ErrInvalidReconcileFrame, len(raw), reconcileMaxFrameBytes)
	}
	buf := make([]byte, 4+len(raw))
	binary.BigEndian.PutUint32(buf[:4], uint32(len(raw)))
	copy(buf[4:], raw)
	_, err = w.Write(buf)
	return err
}

func readFramedCBOR(r io.Reader, dst any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > reconcileMaxFrameBytes {
		return fmt.Errorf("%w: invalid frame size %d", ErrInvalidReconcileFrame, n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	if err := cborDecMode.Unmarshal(buf, dst); err != nil {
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
	var fp [16]byte
	for i := range ids {
		for j := 0; j < 16; j++ {
			fp[j] ^= ids[i][j]
		}
	}
	return fp
}

// listIDsInRange returns all local event IDs in [lower, upper) sorted ascending.
func (l *Log) listIDsInRange(ctx context.Context, lower, upper []byte) ([][32]byte, error) {
	if err := validateRangeBounds(lower, upper); err != nil {
		return nil, err
	}
	if ids, ok := l.idIdx.listInRange(lower, upper); ok {
		return ids, nil
	}
	var (
		rows *sql.Rows
		err  error
	)
	switch {
	case len(lower) == 0 && len(upper) == 0:
		rows, err = l.db.QueryContext(ctx, `SELECT event_id FROM events ORDER BY event_id ASC`)
	case len(lower) == 32 && len(upper) == 0:
		rows, err = l.db.QueryContext(ctx, `SELECT event_id FROM events WHERE event_id >= ? ORDER BY event_id ASC`, lower)
	case len(lower) == 0 && len(upper) == 32:
		rows, err = l.db.QueryContext(ctx, `SELECT event_id FROM events WHERE event_id < ? ORDER BY event_id ASC`, upper)
	default:
		rows, err = l.db.QueryContext(ctx, `SELECT event_id FROM events WHERE event_id >= ? AND event_id < ? ORDER BY event_id ASC`, lower, upper)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids [][32]byte
	for rows.Next() {
		var raw []byte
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

// ComputeRangeFingerprint computes the Negentropy (Count, Fingerprint16) over
// the half-open range [lower, upper) in O(1) memory by streaming rows.
func (l *Log) ComputeRangeFingerprint(ctx context.Context, lower, upper []byte) (RangeFingerprint, error) {
	if err := l.ensureOpen(); err != nil {
		return RangeFingerprint{}, err
	}
	if err := validateRangeBounds(lower, upper); err != nil {
		return RangeFingerprint{}, err
	}
	if cnt, fp, ok := l.idIdx.rangeFingerprint(lower, upper); ok {
		return RangeFingerprint{
			LowerKey:      cloneBound(lower),
			UpperKey:      cloneBound(upper),
			Count:         cnt,
			Fingerprint16: fp,
		}, nil
	}
	var (
		rows *sql.Rows
		err  error
	)
	switch {
	case len(lower) == 0 && len(upper) == 0:
		rows, err = l.db.QueryContext(ctx, `SELECT event_id FROM events ORDER BY event_id ASC`)
	case len(lower) == 32 && len(upper) == 0:
		rows, err = l.db.QueryContext(ctx, `SELECT event_id FROM events WHERE event_id >= ? ORDER BY event_id ASC`, lower)
	case len(lower) == 0 && len(upper) == 32:
		rows, err = l.db.QueryContext(ctx, `SELECT event_id FROM events WHERE event_id < ? ORDER BY event_id ASC`, upper)
	default:
		rows, err = l.db.QueryContext(ctx, `SELECT event_id FROM events WHERE event_id >= ? AND event_id < ? ORDER BY event_id ASC`, lower, upper)
	}
	if err != nil {
		return RangeFingerprint{}, err
	}
	defer rows.Close()

	var (
		fp    [16]byte
		count uint64
		raw   []byte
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
	return RangeFingerprint{
		LowerKey:      cloneBound(lower),
		UpperKey:      cloneBound(upper),
		Count:         count,
		Fingerprint16: fp,
	}, nil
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
			endIdx = (n * (b + 1)) / factor
			if endIdx <= startIdx {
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
		out = append(out, RangeFingerprint{
			LowerKey:      curLower,
			UpperKey:      nextUpper,
			Count:         uint64(len(slice)),
			Fingerprint16: computeFingerprint16(slice),
		})
		if endIdx >= n {
			break
		}
		curLower = nextUpper
		startIdx = endIdx
	}
	return out
}

func (l *Log) reconcileHandshake(rw io.ReadWriteCloser, expectedRemote [32]byte) (initiator bool, remotePeer [32]byte, err error) {
	var localHello [reconcileHelloSize]byte
	copy(localHello[0:4], reconcileHelloMagic)
	localHello[4] = reconcileProtoVersion
	copy(localHello[8:40], l.peerID[:])
	if _, err := rand.Read(localHello[40:48]); err != nil {
		return false, [32]byte{}, fmt.Errorf("generate reconcile nonce: %w", err)
	}

	writeErrCh := make(chan error, 1)
	go func() {
		_, werr := rw.Write(localHello[:])
		writeErrCh <- werr
	}()

	var remoteHello [reconcileHelloSize]byte
	_, rerr := io.ReadFull(rw, remoteHello[:])
	if rerr != nil {
		if d, ok := rw.(deadliner); ok {
			_ = d.SetDeadline(time.Now())
		}
		<-writeErrCh
		return false, [32]byte{}, fmt.Errorf("read reconcile hello: %w", rerr)
	}
	if werr := <-writeErrCh; werr != nil {
		return false, [32]byte{}, fmt.Errorf("write reconcile hello: %w", werr)
	}

	if string(remoteHello[0:4]) != reconcileHelloMagic || remoteHello[4] != reconcileProtoVersion {
		return false, [32]byte{}, fmt.Errorf("%w: invalid reconcile hello header", ErrInvalidReconcileFrame)
	}
	copy(remotePeer[:], remoteHello[8:40])
	if expectedRemote != [32]byte{} && remotePeer != expectedRemote {
		return false, [32]byte{}, fmt.Errorf("%w: got %x, expected %x", ErrPeerMismatch, remotePeer[:4], expectedRemote[:4])
	}

	cmp := bytes.Compare(l.peerID[:], remotePeer[:])
	if cmp == 0 {
		cmp = bytes.Compare(localHello[40:48], remoteHello[40:48])
	}
	return cmp < 0, remotePeer, nil
}

type reconcileSession struct {
	log              *Log
	threshold        int
	splitFactor      int
	batchSize        int
	pendingSendQueue [][32]byte
	queuedOrSent     map[[32]byte]struct{}
	requestedWant    map[[32]byte]struct{}
	stats            ReconcileStats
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

	// 1. Verify and ingest all received signed events atomically before computing replies.
	if len(in.Events) > 0 {
		batch := make([]Event, len(in.Events))
		for i, we := range in.Events {
			batch[i] = fromWireEvent(we)
		}
		newlyInserted, err := s.log.appendBatchReturning(ctx, batch)
		if err != nil {
			return reconcileMsg{}, false, fmt.Errorf("ingest event batch: %w", err)
		}
		s.stats.Received += len(newlyInserted)
		s.stats.ReceivedEvents = append(s.stats.ReceivedEvents, newlyInserted...)
		for _, ev := range newlyInserted {
			if s.stats.MinReceivedHLC.IsZero() || ev.HLC.Compare(s.stats.MinReceivedHLC) < 0 {
				s.stats.MinReceivedHLC = ev.HLC
			}
		}
	}

	var out reconcileMsg

	// 2. Fulfill explicit event requests from peer.
	for _, wantID := range in.WantIDs {
		s.enqueueSend(wantID)
	}

	// 3. Diff peer ID lists for small ranges against our local IDs in the same range.
	for _, idl := range in.IDLists {
		if err := validateRangeBounds(idl.LowerKey, idl.UpperKey); err != nil {
			return reconcileMsg{}, false, err
		}
		localIDs, err := s.log.listIDsInRange(ctx, idl.LowerKey, idl.UpperKey)
		if err != nil {
			return reconcileMsg{}, false, err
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
	}

	// 4. Compare or subdivide Negentropy fingerprint ranges.
	for _, r := range in.Ranges {
		if err := validateRangeBounds(r.LowerKey, r.UpperKey); err != nil {
			return reconcileMsg{}, false, err
		}
		localFPRes, err := s.log.ComputeRangeFingerprint(ctx, r.LowerKey, r.UpperKey)
		if err != nil {
			return reconcileMsg{}, false, err
		}
		if localFPRes.Count == r.Count && localFPRes.Fingerprint16 == r.Fingerprint16 {
			s.stats.SkippedRanges++
			continue
		}
		localIDs, err := s.log.listIDsInRange(ctx, r.LowerKey, r.UpperKey)
		if err != nil {
			return reconcileMsg{}, false, err
		}
		localCount := uint64(len(localIDs))

		// Peer has zero items in this range: directly enqueue all local items.
		if r.Count == 0 && localCount > 0 {
			for _, id := range localIDs {
				s.enqueueSend(id)
			}
			continue
		}
		// Local has zero or few items: exchange raw event_id list for this range.
		if len(localIDs) <= s.threshold {
			out.IDLists = append(out.IDLists, idListRange{
				LowerKey: cloneBound(r.LowerKey),
				UpperKey: cloneBound(r.UpperKey),
				IDs:      localIDs,
			})
			continue
		}
		// Both sides differ and local range exceeds threshold: subdivide and recurse.
		out.Ranges = append(out.Ranges, splitRangeFingerprints(r.LowerKey, r.UpperKey, localIDs, s.splitFactor)...)
	}

	// 5. Drain up to one batch of queued outgoing signed events.
	eventsBatch, err := s.drainSendBatch(ctx)
	if err != nil {
		return reconcileMsg{}, false, err
	}
	out.Events = eventsBatch
	out.MoreToSend = len(s.pendingSendQueue) > 0

	localHasWork := len(out.Ranges) > 0 || len(out.IDLists) > 0 || len(out.WantIDs) > 0 || len(out.Events) > 0 || out.MoreToSend

	// Termination protocol:
	// - If peer sent Done and we have no work left, exit without sending another frame.
	if in.Done && !localHasWork {
		return reconcileMsg{}, true, nil
	}
	// - Only send Done once we have no remaining work or unacknowledged outgoing events
	//   and the peer has no queued batches left, guaranteeing both peers have committed
	//   all exchanged events before Reconcile returns.
	if !localHasWork && !in.MoreToSend {
		out.Done = true
		return out, true, nil
	}
	return out, false, nil
}

// Reconcile performs bidirectional Negentropy range-based set reconciliation
// over rw (such as a QUIC mesh.StreamEventSync stream or net.Pipe).
// Both peers call Reconcile concurrently on opposite ends of the stream.
// If remotePeer is non-zero, the peer identity presented during handshake must match.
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

	initiator, _, err := l.reconcileHandshake(rw, remotePeer)
	if err != nil {
		if ctx.Err() != nil {
			return ReconcileStats{}, ctx.Err()
		}
		return ReconcileStats{}, err
	}

	br := bufio.NewReaderSize(rw, 64*1024)

	sess := &reconcileSession{
		log:           l,
		threshold:     DefaultRangeThreshold,
		splitFactor:   DefaultSplitFactor,
		batchSize:     DefaultEventBatchSize,
		queuedOrSent:  make(map[[32]byte]struct{}),
		requestedWant: make(map[[32]byte]struct{}),
	}

	if initiator {
		rootFP, err := l.ComputeRangeFingerprint(ctx, nil, nil)
		if err != nil {
			return sess.stats, err
		}
		var first reconcileMsg
		if rootFP.Count <= uint64(sess.threshold) {
			allIDs, err := l.listIDsInRange(ctx, nil, nil)
			if err != nil {
				return sess.stats, err
			}
			first.IDLists = []idListRange{{IDs: allIDs}}
		} else {
			first.Ranges = []RangeFingerprint{{
				Count:         rootFP.Count,
				Fingerprint16: rootFP.Fingerprint16,
			}}
		}
		sess.stats.Rounds++
		if err := writeFramedCBOR(rw, first); err != nil {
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
		if err := readFramedCBOR(br, &in); err != nil {
			if ctx.Err() != nil {
				return sess.stats, ctx.Err()
			}
			return sess.stats, fmt.Errorf("read reconcile message: %w", err)
		}

		out, finished, err := sess.processIncoming(ctx, in)
		if err != nil {
			return sess.stats, err
		}

		// When in.Done is true and we have nothing left to send, exit without writing.
		if in.Done && finished && !out.Done {
			return sess.stats, nil
		}

		sess.stats.Rounds++
		if err := writeFramedCBOR(rw, out); err != nil {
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
