package durable

import (
	"bot-hub/internal/eventlog"
	"context"
	"encoding/hex"
	"errors"
	"time"
)

// EventLogSinkAdapter adapts an eventlog.Log (or any eventlog.Appender + eventlog.Reader pair)
// onto durable.EventLogSink so durable task steps and epoch-fenced leases persist directly
// in the signed, HLC-ordered causal event log and replicate across mesh peers.
type EventLogSinkAdapter struct {
	appender eventlog.Appender
	reader   eventlog.Reader
}

var _ EventLogSink = (*EventLogSinkAdapter)(nil)

// NewEventLogSinkAdapter wraps log as a durable.EventLogSink.
func NewEventLogSinkAdapter(log *eventlog.Log) (*EventLogSinkAdapter, error) {
	if log == nil {
		return nil, errors.New("event log is required")
	}
	return &EventLogSinkAdapter{
		appender: log,
		reader:   log,
	}, nil
}

// NewEventLogSinkFromInterfaces wraps separate eventlog.Appender and eventlog.Reader
// implementations as a durable.EventLogSink.
func NewEventLogSinkFromInterfaces(appender eventlog.Appender, reader eventlog.Reader) (*EventLogSinkAdapter, error) {
	if appender == nil {
		return nil, errors.New("event log appender is required")
	}
	if reader == nil {
		return nil, errors.New("event log reader is required")
	}
	return &EventLogSinkAdapter{
		appender: appender,
		reader:   reader,
	}, nil
}

// AppendEvent appends a signed local event into streamID in the underlying eventlog.
func (a *EventLogSinkAdapter) AppendEvent(ctx context.Context, streamID, kind string, payload []byte) error {
	if a == nil || a.appender == nil {
		return errors.New("event log appender unavailable")
	}
	_, err := a.appender.AppendLocal(ctx, streamID, kind, payload)
	return err
}

// ReadStream queries all events for streamID in strict total HLC order
// (hlc_ms, hlc_seq, author_peer, event_id).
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
		out = append(out, EventLogEntry{
			StreamID:   ev.StreamID,
			Kind:       ev.Kind,
			Payload:    ev.Payload,
			AuthorPeer: hex.EncodeToString(ev.AuthorPeer[:]),
			Timestamp:  time.UnixMilli(ev.HLC.PhysicalMs).UTC(),
		})
	}
	return out, nil
}

// NewEventLogBackedStepStore constructs an EventLogStepStore reading and writing
// directly on top of log.
func NewEventLogBackedStepStore(log *eventlog.Log, opts ...EventLogOption) (*EventLogStepStore, error) {
	sink, err := NewEventLogSinkAdapter(log)
	if err != nil {
		return nil, err
	}
	return NewEventLogStepStore(sink, opts...), nil
}

// NewMirroredEventLogStepStore wraps primary (such as *SQLiteStepStore) with a
// MirroredStepLog that mirrors every committed step and lease transition into log.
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
