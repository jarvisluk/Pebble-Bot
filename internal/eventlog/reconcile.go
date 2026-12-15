package eventlog

import (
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

const reconcileHelloMagic, reconcileProtoVersion, reconcileHelloSize, reconcileMaxFrameBytes, reconcileMaxRounds, reconcileMaxRangesPerMsg, reconcileMaxIDListsPerMsg, DefaultRangeThreshold, DefaultSplitFactor, DefaultEventBatchSize = "PBLN", byte(1), 4 + 1 + 3 + 32 + 8, 16 << 20, 1024, 4096, 4096, 32, 4, 128

var ErrInvalidReconcileFrame, ErrInvalidRange, ErrPeerMismatch, ErrReconcileMaxRounds = errors.New("invalid reconcile protocol frame"), errors.New("invalid reconcile range bounds"), errors.New("remote peer id mismatch"), errors.New("reconcile exceeded maximum rounds")

type ReconcileStats struct {
	Sent, Received, SkippedRanges, Rounds int
	MinReceivedHLC                        HLC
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
	zzIf(payload == nil, func() { payload = []byte{} })
	return wireEvent{ID: ev.ID, StreamID: ev.StreamID, HLCMs: ev.HLC.PhysicalMs, HLCSeq: ev.HLC.Logical, AuthorPeer: ev.AuthorPeer, Kind: ev.Kind, Payload: payload, Sig: ev.Sig}
}
func fromWireEvent(we wireEvent) Event {
	payload := we.Payload
	zzIf(payload == nil, func() { payload = []byte{} })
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
		zzIf(ctx.Err() == nil, func() { _ = d.SetDeadline(time.Time{}) })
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
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(raw) > 0 {
		if _, err := w.Write(raw); err != nil {
			return err
		}
	}
	return nil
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
func (l *Log) listIDsInRange(ctx context.Context, lower, upper []byte) ([][32]byte, error) {
	if err := validateRangeBounds(lower, upper); err != nil {
		return nil, err
	}
	var rows *sql.Rows
	var err error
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
func (l *Log) ComputeRangeFingerprint(ctx context.Context, lower, upper []byte) (RangeFingerprint, error) {
	if err := l.ensureOpen(); err != nil {
		return RangeFingerprint{}, err
	}
	if err := validateRangeBounds(lower, upper); err != nil {
		return RangeFingerprint{}, err
	}
	var rows *sql.Rows
	var err error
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
	var fp [16]byte
	var count uint64
	var raw []byte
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
	factor = max(factor, 2)
	zzIf(n < factor, func() { factor = n })
	out, curLower, startIdx := make([]RangeFingerprint, 0, factor), cloneBound(lower), 0
	for b := 0; b < factor; b++ {
		var endIdx int
		var nextUpper []byte
		if b == factor-1 {
			endIdx = n
			nextUpper = cloneBound(upper)
		} else {
			endIdx = (n * (b + 1)) / factor
			zzIf(endIdx <= startIdx, func() { endIdx = startIdx + 1 })
			if endIdx >= n {
				endIdx = n
				nextUpper = cloneBound(upper)
			} else {
				nextUpper = cloneBound(ids[endIdx][:])
			}
		}
		slice := ids[startIdx:endIdx]
		out = append(out, RangeFingerprint{LowerKey: curLower, UpperKey: nextUpper, Count: uint64(len(slice)), Fingerprint16: computeFingerprint16(slice)})
		if endIdx >= n {
			break
		}
		curLower, startIdx = nextUpper, endIdx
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
	if _, rerr := io.ReadFull(rw, remoteHello[:]); rerr != nil {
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
	zzIf(cmp == 0, func() { cmp = bytes.Compare(localHello[40:48], remoteHello[40:48]) })
	return cmp < 0, remotePeer, nil
}

type reconcileSession struct {
	log                               *Log
	threshold, splitFactor, batchSize int
	pendingSendQueue                  [][32]byte
	queuedOrSent, requestedWant       map[[32]byte]struct{}
	stats                             ReconcileStats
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
	zzIf(n > s.batchSize, func() { n = s.batchSize })
	batchIDs := s.pendingSendQueue[:n]
	s.pendingSendQueue = s.pendingSendQueue[n:]
	events := make([]wireEvent, 0, len(batchIDs))
	for _, id := range batchIDs {
		ev, ok, err := s.log.GetEvent(ctx, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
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
		newlyInserted, err := s.log.appendBatchReturning(ctx, batch)
		if err != nil {
			return reconcileMsg{}, false, fmt.Errorf("ingest event batch: %w", err)
		}
		s.stats.Received += len(newlyInserted)
		for _, ev := range newlyInserted {
			zzIf(s.stats.MinReceivedHLC.IsZero() || ev.HLC.Compare(s.stats.MinReceivedHLC) < 0, func() { s.stats.MinReceivedHLC = ev.HLC })
		}
	}
	var out reconcileMsg
	for _, wantID := range in.WantIDs {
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
		localSet := make(map[[32]byte]struct{}, len(localIDs))
		for _, id := range localIDs {
			localSet[id] = struct{}{}
		}
		peerSet := make(map[[32]byte]struct{}, len(idl.IDs))
		for _, id := range idl.IDs {
			peerSet[id] = struct{}{}
			if _, have := localSet[id]; !have {
				if _, alreadyWanted := s.requestedWant[id]; !alreadyWanted {
					s.requestedWant[id], out.WantIDs = struct{}{}, append(out.WantIDs, id)
				}
			}
		}
		for _, id := range localIDs {
			if _, peerHas := peerSet[id]; !peerHas {
				s.enqueueSend(id)
			}
		}
	}
	for _, r := range in.Ranges {
		if err := validateRangeBounds(r.LowerKey, r.UpperKey); err != nil {
			return reconcileMsg{}, false, err
		}
		localIDs, err := s.log.listIDsInRange(ctx, r.LowerKey, r.UpperKey)
		if err != nil {
			return reconcileMsg{}, false, err
		}
		localCount := uint64(len(localIDs))
		if localFP := computeFingerprint16(localIDs); localCount == r.Count && localFP == r.Fingerprint16 {
			s.stats.SkippedRanges++
			continue
		}
		if r.Count == 0 && localCount > 0 {
			for _, id := range localIDs {
				s.enqueueSend(id)
			}
			continue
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
	out.Events, out.MoreToSend = eventsBatch, len(s.pendingSendQueue) > 0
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
	sess := &reconcileSession{log: l, threshold: DefaultRangeThreshold, splitFactor: DefaultSplitFactor, batchSize: DefaultEventBatchSize, queuedOrSent: make(map[[32]byte]struct{}), requestedWant: make(map[[32]byte]struct{})}
	if initiator {
		allIDs, err := l.listIDsInRange(ctx, nil, nil)
		if err != nil {
			return sess.stats, err
		}
		var first reconcileMsg
		if len(allIDs) <= sess.threshold {
			first.IDLists = []idListRange{{IDs: allIDs}}
		} else {
			first.Ranges = []RangeFingerprint{{Count: uint64(len(allIDs)), Fingerprint16: computeFingerprint16(allIDs)}}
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
		if err := readFramedCBOR(rw, &in); err != nil {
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
