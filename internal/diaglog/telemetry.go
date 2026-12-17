// GENERATED FROM pebble-kit/diaglog/telemetry.go
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-diaglog.sh to update.

package diaglog

const (
	LevelDebug = "debug"
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"

	CategoryPerf      = "perf"
	CategoryDesktop   = "desktop"
	CategorySpeedtest = "speedtest"
	CategoryMesh      = "mesh"
)

// TelemetryFunc is a lightweight, nil-safe callback for emitting structured diagnostic events.
type TelemetryFunc func(level, category, msg string, fields map[string]string)

// Emit invokes fn if non-nil.
func Emit(fn TelemetryFunc, level, category, msg string, fields map[string]string) {
	if fn != nil {
		fn(level, category, msg, fields)
	}
}

// Sink returns a TelemetryFunc that appends emitted events into Store with the given source metadata.
// If s is nil, Sink returns nil.
func (s *Store) Sink(source, sourceID, sourceName string) TelemetryFunc {
	if s == nil {
		return nil
	}
	return func(level, category, msg string, fields map[string]string) {
		s.Append(Entry{
			Level:      level,
			Source:     source,
			SourceID:   sourceID,
			SourceName: sourceName,
			Category:   category,
			Message:    msg,
			Fields:     fields,
		})
	}
}
