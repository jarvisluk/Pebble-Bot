package durable

import (
	"bot-hub/internal/eventlog"
	"context"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

type streamCursorState struct {
	seenLen int
	cursor  eventlog.StreamCursor
}

type streamCursorQuerier interface {
	QueryStreamAfterCursor(ctx context.Context, streamID string, after eventlog.StreamCursor, limit int) ([]eventlog.Event, error)
}

type EventLogSinkAdapter struct {
	appender eventlog.Appender
	reader   eventlog.Reader
	mu       sync.Mutex
	cursors  map[string]streamCursorState
}

var _ EventLogSink = (*EventLogSinkAdapter)(nil)
var _ eventLogTailReader = (*EventLogSinkAdapter)(nil)
var _ eventLogLeaseTailReader = (*EventLogSinkAdapter)(nil)

func NewEventLogSinkAdapter(log *eventlog.Log) (*EventLogSinkAdapter, error) {
	if log == nil {
		return nil, errors.New("event log is required")
	}
	return &EventLogSinkAdapter{appender: log, reader: log}, nil
}
func NewEventLogSinkFromInterfaces(appender eventlog.Appender, reader eventlog.Reader) (*EventLogSinkAdapter, error) {
	if appender == nil {
		return nil, errors.New("event log appender is required")
	}
	if reader == nil {
		return nil, errors.New("event log reader is required")
	}
	return &EventLogSinkAdapter{appender: appender, reader: reader}, nil
}
func (a *EventLogSinkAdapter) AppendEvent(ctx context.Context, streamID, kind string, payload []byte) error {
	if a == nil || a.appender == nil {
		return errors.New("event log appender unavailable")
	}
	_, err := a.appender.AppendLocal(ctx, streamID, kind, payload)
	return err
}
func (a *EventLogSinkAdapter) ReadStream(ctx context.Context, streamID string) ([]EventLogEntry, error) {
	if a == nil || a.reader == nil {
		return nil, errors.New("event log reader unavailable")
	}
	events, err := a.reader.QueryStream(ctx, streamID, eventlog.HLC{}, 0)
	if err != nil {
		return nil, err
	}
	out := make([]EventLogEntry, 0, len(events))
	for _, ev := range events {
		out = append(out, EventLogEntry{StreamID: ev.StreamID, Kind: ev.Kind, Payload: ev.Payload, AuthorPeer: hex.EncodeToString(ev.AuthorPeer[:]), Timestamp: time.UnixMilli(ev.HLC.PhysicalMs).UTC()})
	}
	return out, nil
}
func (a *EventLogSinkAdapter) ReadStreamFrom(ctx context.Context, streamID string, afterIdx int) ([]EventLogEntry, int, error) {
	return a.readStreamFrom(ctx, streamID, afterIdx, false)
}
func (a *EventLogSinkAdapter) ReadLeaseTailFrom(ctx context.Context, streamID string, afterIdx int) ([]EventLogEntry, int, error) {
	return a.readStreamFrom(ctx, streamID, afterIdx, true)
}
func (a *EventLogSinkAdapter) readStreamFrom(ctx context.Context, streamID string, afterIdx int, leaseOnly bool) ([]EventLogEntry, int, error) {
	if a == nil || a.reader == nil {
		return nil, 0, errors.New("event log reader unavailable")
	}
	cq, ok := a.reader.(streamCursorQuerier)
	if !ok {
		all, err := a.ReadStream(ctx, streamID)
		if err != nil {
			return nil, 0, err
		}
		if afterIdx < 0 || afterIdx > len(all) {
			return all, len(all), nil
		}
		return all[afterIdx:], len(all), nil
	}
	var afterCur eventlog.StreamCursor
	useCursor := false
	if afterIdx > 0 {
		a.mu.Lock()
		if st, hit := a.cursors[streamID]; hit && st.seenLen == afterIdx {
			afterCur = st.cursor
			useCursor = true
		}
		a.mu.Unlock()
	}
	var events []eventlog.Event
	var err error
	origAfter := afterIdx
	if useCursor {
		events, err = cq.QueryStreamAfterCursor(ctx, streamID, afterCur, 0)
	} else {
		events, err = a.reader.QueryStream(ctx, streamID, eventlog.HLC{}, 0)
		afterIdx = 0
	}
	if err != nil {
		return nil, 0, err
	}
	totalLen := afterIdx + len(events)
	if len(events) > 0 {
		lastCur := events[len(events)-1].Cursor()
		a.mu.Lock()
		if a.cursors == nil || len(a.cursors) >= maxEventLogLeaseCacheEntries {
			a.cursors = make(map[string]streamCursorState, 64)
		}
		a.cursors[streamID] = streamCursorState{seenLen: totalLen, cursor: lastCur}
		a.mu.Unlock()
	}
	if !useCursor && origAfter > 0 {
		if origAfter > len(events) {
			return nil, totalLen, nil
		}
		events = events[origAfter:]
	}
	if len(events) == 0 {
		return nil, totalLen, nil
	}
	out := make([]EventLogEntry, 0, len(events))
	for _, ev := range events {
		if leaseOnly {
			if ev.Kind != EventLogKindLease {
				continue
			}
			out = append(out, EventLogEntry{StreamID: ev.StreamID, Kind: ev.Kind, Payload: ev.Payload})
			continue
		}
		out = append(out, EventLogEntry{StreamID: ev.StreamID, Kind: ev.Kind, Payload: ev.Payload, AuthorPeer: hex.EncodeToString(ev.AuthorPeer[:]), Timestamp: time.UnixMilli(ev.HLC.PhysicalMs).UTC()})
	}
	return out, totalLen, nil
}
func NewEventLogBackedStepStore(log *eventlog.Log, opts ...EventLogOption) (*EventLogStepStore, error) {
	sink, err := NewEventLogSinkAdapter(log)
	if err != nil {
		return nil, err
	}
	return NewEventLogStepStore(sink, opts...), nil
}
func NewMirroredEventLogStepStore(primary StepLog, log *eventlog.Log, streamPrefix string) (*MirroredStepLog, error) {
	if primary == nil {
		return nil, errors.New("primary step log is required")
	}
	sink, err := NewEventLogSinkAdapter(log)
	if err != nil {
		return nil, err
	}
	return NewMirroredStepLog(primary, sink, streamPrefix), nil
}
