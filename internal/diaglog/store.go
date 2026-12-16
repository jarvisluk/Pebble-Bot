package diaglog

import (
	"bufio"
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const DefaultCapacity, DefaultMaxFileBytes, MaxMessageBytes, MaxFieldsPerEntry, MaxFieldKeyBytes, MaxFieldValBytes, MaxBatchEntries = 4000, 2 << 20, 1024, 32, 48, 256, 100

type Entry struct {
	Seq        uint64            `json:"seq"`
	TS         int64             `json:"ts"`
	Level      string            `json:"level"`
	Source     string            `json:"source"`
	SourceID   string            `json:"sourceId,omitempty"`
	SourceName string            `json:"sourceName,omitempty"`
	Category   string            `json:"category"`
	Message    string            `json:"message"`
	Fields     map[string]string `json:"fields,omitempty"`
}
type SourceSummary struct {
	Source     string `json:"source"`
	SourceID   string `json:"sourceId,omitempty"`
	SourceName string `json:"sourceName,omitempty"`
	Count      int    `json:"count"`
	LastTS     int64  `json:"lastTs"`
	ErrorCount int    `json:"errorCount,omitempty"`
}
type QueryFilter struct {
	Source, SourceID, Category, Level, Query string
	SinceSeq                                 uint64
	SinceTS                                  int64
	Limit                                    int
}
type QueryResult struct {
	Entries   []Entry         `json:"entries"`
	LatestSeq uint64          `json:"latestSeq"`
	Sources   []SourceSummary `json:"sources"`
	Total     int             `json:"total"`
}
type Store struct {
	mu           sync.RWMutex
	cap          int
	entries      []Entry
	nextSeq      uint64
	filePath     string
	maxFileBytes int64
}

var bearerRedactRe = regexp.MustCompile(`(?i)\b(bearer\s+)[a-z0-9._\-+/=]{8,}`)

func NewStore(filePath string, capacity int) *Store {
	zzIf(capacity <= 0, func() { capacity = DefaultCapacity })
	s := &Store{cap: capacity, entries: make([]Entry, 0, min(capacity, 256)), filePath: strings.TrimSpace(filePath), maxFileBytes: DefaultMaxFileBytes}
	zzIf(s.filePath != "", func() { s.loadTailFromDisk() })
	return s
}
func (s *Store) Append(e Entry) Entry {
	out := s.AppendBatch([]Entry{e})
	if len(out) == 0 {
		return Entry{}
	}
	return out[0]
}
func (s *Store) AppendBatch(in []Entry) []Entry {
	if s == nil || len(in) == 0 {
		return nil
	}
	zzIf(len(in) > MaxBatchEntries, func() { in = in[len(in)-MaxBatchEntries:] })
	nowMs, sanitized := time.Now().UTC().UnixMilli(), make([]Entry, 0, len(in))
	for _, raw := range in {
		clean := sanitizeEntry(raw, nowMs)
		if clean.Message == "" {
			continue
		}
		sanitized = append(sanitized, clean)
	}
	if len(sanitized) == 0 {
		return nil
	}
	s.mu.Lock()
	for i := range sanitized {
		s.nextSeq++
		if sanitized[i].Seq = s.nextSeq; len(s.entries) >= s.cap {
			drop := len(s.entries) - s.cap + 1
			copy(s.entries, s.entries[drop:])
			s.entries = s.entries[:len(s.entries)-drop]
		}
		s.entries = append(s.entries, sanitized[i])
	}
	path, maxBytes := s.filePath, s.maxFileBytes
	s.mu.Unlock()
	zzIf(path != "", func() { s.appendToDisk(path, maxBytes, sanitized) })
	return sanitized
}
func (s *Store) Query(f QueryFilter) QueryResult {
	if s == nil {
		return QueryResult{Entries: []Entry{}, Sources: []SourceSummary{}}
	}
	limit := f.Limit
	zzIf(limit <= 0, func() { limit = 200 })
	limit = min(limit, 1000)
	wantSource, wantSourceID, wantCategory, wantLevel := strings.ToLower(strings.TrimSpace(f.Source)), strings.TrimSpace(f.SourceID), strings.ToLower(strings.TrimSpace(f.Category)), strings.ToLower(strings.TrimSpace(f.Level))
	wantMinRank, wantQuery := levelRank(wantLevel), strings.ToLower(strings.TrimSpace(f.Query))
	s.mu.RLock()
	latestSeq, total, srcMap := s.nextSeq, len(s.entries), make(map[string]*SourceSummary)
	for _, e := range s.entries {
		key := e.Source + "|" + e.SourceID
		sum := srcMap[key]
		if sum == nil {
			sum = &SourceSummary{Source: e.Source, SourceID: e.SourceID, SourceName: e.SourceName}
			srcMap[key] = sum
		}
		zzIf(sum.SourceName == "" && e.SourceName != "", func() { sum.SourceName = e.SourceName })
		sum.Count++
		zzIf(e.TS > sum.LastTS, func() { sum.LastTS = e.TS })
		zzIf(e.Level == "error" || e.Level == "warn", func() { sum.ErrorCount++ })
	}
	matched := make([]Entry, 0, min(limit, len(s.entries)))
	for i := len(s.entries) - 1; i >= 0; i-- {
		e := s.entries[i]
		if f.SinceSeq > 0 && e.Seq <= f.SinceSeq {
			break
		}
		if f.SinceTS > 0 && e.TS < f.SinceTS {
			continue
		}
		if wantSource != "" && wantSource != "all" && e.Source != wantSource {
			continue
		}
		if wantSourceID != "" && e.SourceID != wantSourceID {
			continue
		}
		if wantCategory != "" && wantCategory != "all" && e.Category != wantCategory {
			continue
		}
		if wantLevel != "" && wantLevel != "all" && levelRank(e.Level) < wantMinRank {
			continue
		}
		if wantQuery != "" && !matchesQuery(e, wantQuery) {
			continue
		}
		if matched = append(matched, cloneEntry(e)); len(matched) >= limit {
			break
		}
	}
	s.mu.RUnlock()
	for i, j := 0, len(matched)-1; i < j; i, j = i+1, j-1 {
		matched[i], matched[j] = matched[j], matched[i]
	}
	sources := make([]SourceSummary, 0, len(srcMap))
	for _, sum := range srcMap {
		sources = append(sources, *sum)
	}
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].LastTS != sources[j].LastTS {
			return sources[i].LastTS > sources[j].LastTS
		}
		if sources[i].Source != sources[j].Source {
			return sources[i].Source < sources[j].Source
		}
		return sources[i].SourceID < sources[j].SourceID
	})
	return QueryResult{Entries: matched, LatestSeq: latestSeq, Sources: sources, Total: total}
}
func (s *Store) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.entries = s.entries[:0]
	path := s.filePath
	s.mu.Unlock()
	if path != "" {
		_ = os.Remove(path)
		_ = os.Remove(path + ".1")
	}
}
func (s *Store) FilePath() string {
	if s == nil {
		return ""
	}
	return s.filePath
}
func (s *Store) loadTailFromDisk() {
	f, err := os.Open(s.filePath)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 256<<10)
	loaded := make([]Entry, 0, min(s.cap, 256))
	var maxSeq uint64
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e Entry
		if json.Unmarshal([]byte(line), &e) != nil || strings.TrimSpace(e.Message) == "" {
			continue
		}
		zzIf(e.Seq > maxSeq, func() { maxSeq = e.Seq })
		if len(loaded) >= s.cap {
			copy(loaded, loaded[1:])
			loaded[len(loaded)-1] = e
		} else {
			loaded = append(loaded, e)
		}
	}
	s.entries, s.nextSeq = loaded, maxSeq
}
func (s *Store) appendToDisk(path string, maxBytes int64, batch []Entry) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	if maxBytes > 0 {
		if info, err := os.Stat(path); err == nil && info.Size() >= maxBytes {
			_ = os.Remove(path + ".1")
			_ = os.Rename(path, path+".1")
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	for _, e := range batch {
		raw, merr := json.Marshal(e)
		if merr != nil {
			continue
		}
		raw = append(raw, '\n')
		_, _ = f.Write(raw)
	}
}
func NormalizeLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug", "trace":
		return "debug"
	case "warn", "warning":
		return "warn"
	case "error", "err", "fatal":
		return "error"
	default:
		return "info"
	}
}
func NormalizeSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "hub", "server":
		return "hub"
	case "node", "host-daemon":
		return "node"
	case "ios", "iphone":
		return "ios"
	case "ipados", "ipad":
		return "ipados"
	case "macos", "mac":
		return "macos"
	case "android":
		return "android"
	case "web", "browser":
		return "web"
	default:
		return "client"
	}
}
func levelRank(lvl string) int {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "debug":
		return 1
	case "info":
		return 2
	case "warn", "warning":
		return 3
	case "error", "err":
		return 4
	default:
		return 0
	}
}
func sanitizeEntry(raw Entry, nowMs int64) Entry {
	ts := raw.TS
	zzIf(ts <= 0, func() { ts = nowMs })
	cat := strings.ToLower(strings.TrimSpace(raw.Category))
	cat = cmp.Or(cat, "general")
	cat = truncateStr(cat, 32)
	msg := redactSensitiveText(strings.TrimSpace(raw.Message))
	msg = truncateStr(msg, MaxMessageBytes)
	var fields map[string]string
	if len(raw.Fields) > 0 {
		fields = make(map[string]string, min(len(raw.Fields), MaxFieldsPerEntry))
		keys := make([]string, 0, len(raw.Fields))
		for k := range raw.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if len(fields) >= MaxFieldsPerEntry {
				break
			}
			cleanKey := truncateStr(strings.TrimSpace(k), MaxFieldKeyBytes)
			if cleanKey == "" {
				continue
			}
			if isSensitiveKey(cleanKey) {
				fields[cleanKey] = "[redacted]"
				continue
			}
			val := redactSensitiveText(strings.TrimSpace(raw.Fields[k]))
			fields[cleanKey] = truncateStr(val, MaxFieldValBytes)
		}
		zzIf(len(fields) == 0, func() { fields = nil })
	}
	return Entry{TS: ts, Level: NormalizeLevel(raw.Level), Source: NormalizeSource(raw.Source), SourceID: truncateStr(strings.TrimSpace(raw.SourceID), 64), SourceName: truncateStr(strings.TrimSpace(raw.SourceName), 64), Category: cat, Message: msg, Fields: fields}
}
func isSensitiveKey(k string) bool {
	low := strings.ToLower(k)
	for _, needle := range []string{"secret", "password", "passwd", "authorization", "bearer", "cookie", "apikey", "api_key", "private"} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	if !strings.Contains(low, "token") {
		return false
	}
	if !strings.HasSuffix(low, "tokens") {
		return true
	}
	for _, authNeedle := range []string{"auth", "access", "refresh", "api", "session", "csrf", "oauth", "jwt", "cred", "sign"} {
		if strings.Contains(low, authNeedle) {
			return true
		}
	}
	return false
}
func redactSensitiveText(s string) string {
	if s == "" {
		return ""
	}
	return bearerRedactRe.ReplaceAllString(s, "${1}[redacted]")
}
func truncateStr(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	b := []byte(s[:maxBytes])
	for len(b) > 0 && (b[len(b)-1]&0xc0) == 0x80 {
		b = b[:len(b)-1]
	}
	return string(b)
}
func cloneEntry(e Entry) Entry {
	cp := e
	if len(e.Fields) > 0 {
		cp.Fields = make(map[string]string, len(e.Fields))
		for k, v := range e.Fields {
			cp.Fields[k] = v
		}
	}
	return cp
}
func matchesQuery(e Entry, q string) bool {
	if strings.Contains(strings.ToLower(e.Message), q) || strings.Contains(strings.ToLower(e.Category), q) || strings.Contains(strings.ToLower(e.Source), q) || strings.Contains(strings.ToLower(e.SourceID), q) || strings.Contains(strings.ToLower(e.SourceName), q) {
		return true
	}
	for k, v := range e.Fields {
		if strings.Contains(strings.ToLower(k), q) || strings.Contains(strings.ToLower(v), q) {
			return true
		}
	}
	return false
}
