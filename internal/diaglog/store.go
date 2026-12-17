// GENERATED FROM pebble-kit/diaglog/store.go
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-diaglog.sh to update.

package diaglog

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	DefaultCapacity     = 4000
	DefaultMaxFileBytes = 2 << 20
	MaxMessageBytes     = 1024
	MaxFieldsPerEntry   = 32
	MaxFieldKeyBytes    = 48
	MaxFieldValBytes    = 256
	MaxBatchEntries     = 100
)

const (
	diskBufSize        = 32 << 10
	diskFlushThreshold = 16 << 10
	diskFlushInterval  = 250 * time.Millisecond
	diskQueueCapacity  = 8192
)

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

type sourceKey struct {
	source   string
	sourceID string
}

type Store struct {
	mu           sync.RWMutex
	cap          int
	ring         []Entry
	head         int
	count        int
	nextSeq      uint64
	filePath     string
	maxFileBytes int64
	writer       *diskWriter
}

var (
	bearerRedactRe = regexp.MustCompile(`(?i)\b(bearer\s+)[a-z0-9._\-+/=]{8,}`)

	sensitiveKeyNeedles = []string{
		"secret", "password", "passwd", "authorization",
		"bearer", "cookie", "apikey", "api_key", "private",
	}
	sensitiveTokenAuthNeedles = []string{
		"auth", "access", "refresh", "api", "session",
		"csrf", "oauth", "jwt", "cred", "sign",
	}
)

func NewStore(filePath string, capacity int) *Store {
	return newStoreWithMaxBytes(filePath, capacity, DefaultMaxFileBytes)
}

func newStoreWithMaxBytes(filePath string, capacity int, maxFileBytes int64) *Store {
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	if maxFileBytes < 0 {
		maxFileBytes = DefaultMaxFileBytes
	}
	s := &Store{
		cap:          capacity,
		ring:         make([]Entry, 0, min(capacity, 256)),
		filePath:     strings.TrimSpace(filePath),
		maxFileBytes: maxFileBytes,
	}
	if s.filePath != "" {
		s.loadTailFromDisk()
		s.writer = newDiskWriter(s.filePath, s.maxFileBytes)
	}
	return s
}

func (s *Store) pushRingLocked(e Entry) {
	if len(s.ring) < s.cap {
		s.ring = append(s.ring, e)
		s.count = len(s.ring)
		return
	}
	s.ring[s.head] = e
	s.head++
	if s.head == s.cap {
		s.head = 0
	}
	s.count = s.cap
}

func (s *Store) Append(e Entry) Entry {
	if s == nil {
		return Entry{}
	}
	clean := sanitizeEntry(e, time.Now().UTC().UnixMilli())
	if clean.Message == "" {
		return Entry{}
	}
	s.mu.Lock()
	s.nextSeq++
	clean.Seq = s.nextSeq
	s.pushRingLocked(clean)
	if s.writer != nil {
		s.writer.enqueueOne(clean)
	}
	s.mu.Unlock()
	return clean
}

func (s *Store) AppendBatch(in []Entry) []Entry {
	if s == nil || len(in) == 0 {
		return nil
	}
	if len(in) > MaxBatchEntries {
		in = in[len(in)-MaxBatchEntries:]
	}
	nowMs := time.Now().UTC().UnixMilli()
	sanitized := make([]Entry, 0, len(in))
	for i := range in {
		clean := sanitizeEntry(in[i], nowMs)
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
		sanitized[i].Seq = s.nextSeq
		s.pushRingLocked(sanitized[i])
	}
	if s.writer != nil {
		s.writer.enqueueBatch(sanitized)
	}
	s.mu.Unlock()
	return sanitized
}

func (s *Store) Query(f QueryFilter) QueryResult {
	if s == nil {
		return QueryResult{Entries: []Entry{}, Sources: []SourceSummary{}}
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	limit = min(limit, 1000)
	wantSource := strings.ToLower(strings.TrimSpace(f.Source))
	wantSourceID := strings.TrimSpace(f.SourceID)
	wantCategory := strings.ToLower(strings.TrimSpace(f.Category))
	wantLevel := strings.ToLower(strings.TrimSpace(f.Level))
	wantMinRank := levelRank(wantLevel)
	wantQuery := strings.ToLower(strings.TrimSpace(f.Query))
	qASCII := isASCII(wantQuery)

	s.mu.RLock()
	latestSeq := s.nextSeq
	total := s.count
	srcMap := make(map[sourceKey]*SourceSummary, 8)
	n := len(s.ring)
	if total > 0 {
		idx := s.head
		for rem := total; rem > 0; rem-- {
			e := &s.ring[idx]
			key := sourceKey{source: e.Source, sourceID: e.SourceID}
			sum := srcMap[key]
			if sum == nil {
				sum = &SourceSummary{Source: e.Source, SourceID: e.SourceID, SourceName: e.SourceName}
				srcMap[key] = sum
			}
			if sum.SourceName == "" && e.SourceName != "" {
				sum.SourceName = e.SourceName
			}
			sum.Count++
			if e.TS > sum.LastTS {
				sum.LastTS = e.TS
			}
			if e.Level == "error" || e.Level == "warn" {
				sum.ErrorCount++
			}
			idx++
			if idx == n {
				idx = 0
			}
		}
	}
	matched := make([]Entry, 0, min(limit, total))
	if total > 0 {
		idx := s.head + total - 1
		if idx >= n {
			idx -= n
		}
		for rem := total; rem > 0; rem-- {
			e := &s.ring[idx]
			if f.SinceSeq > 0 && e.Seq <= f.SinceSeq {
				break
			}
			if f.SinceTS > 0 && e.TS < f.SinceTS {
				goto prev
			}
			if wantSource != "" && wantSource != "all" && e.Source != wantSource {
				goto prev
			}
			if wantSourceID != "" && e.SourceID != wantSourceID {
				goto prev
			}
			if wantCategory != "" && wantCategory != "all" && e.Category != wantCategory {
				goto prev
			}
			if wantLevel != "" && wantLevel != "all" && levelRank(e.Level) < wantMinRank {
				goto prev
			}
			if wantQuery != "" && !matchesQuery(e, wantQuery, qASCII) {
				goto prev
			}
			matched = append(matched, cloneEntry(*e))
			if len(matched) >= limit {
				break
			}
		prev:
			idx--
			if idx < 0 {
				idx = n - 1
			}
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
	clear(s.ring)
	s.ring = s.ring[:0]
	s.head = 0
	s.count = 0
	w := s.writer
	s.mu.Unlock()
	if w != nil {
		w.clear()
	}
}

// Flush blocks until all diagnostic log entries currently queued for disk
// persistence have been written and flushed to the underlying OS file.
func (s *Store) Flush() {
	if s == nil || s.writer == nil {
		return
	}
	s.writer.flush()
}

// Close flushes all pending disk writes, closes the underlying log file handle,
// and stops the background writer goroutine. Close is safe to call multiple times.
func (s *Store) Close() error {
	if s == nil || s.writer == nil {
		return nil
	}
	return s.writer.close()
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
	var maxSeq uint64
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e Entry
		if json.Unmarshal(line, &e) != nil || strings.TrimSpace(e.Message) == "" {
			continue
		}
		if e.Seq > maxSeq {
			maxSeq = e.Seq
		}
		s.pushRingLocked(e)
	}
	s.nextSeq = maxSeq
}

type diskWriter struct {
	path         string
	maxFileBytes int64

	qmu         sync.Mutex
	pending     []Entry
	pendingHead int
	closed      bool
	flushReq    []chan struct{}
	clearReq    []chan struct{}

	notify chan struct{}
	done   chan struct{}

	// Owned exclusively by the background goroutine.
	dirReady     bool
	file         *os.File
	bw           *bufio.Writer
	writtenBytes int64
	encBuf       bytes.Buffer
	enc          *json.Encoder
	closeErr     error
}

func newDiskWriter(path string, maxFileBytes int64) *diskWriter {
	w := &diskWriter{
		path:         path,
		maxFileBytes: maxFileBytes,
		pending:      make([]Entry, 0, 64),
		notify:       make(chan struct{}, 1),
		done:         make(chan struct{}),
	}
	w.enc = json.NewEncoder(&w.encBuf)
	go w.run()
	return w
}

func (w *diskWriter) signal() {
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

func (w *diskWriter) pushPendingLocked(e Entry) {
	if len(w.pending) < diskQueueCapacity {
		w.pending = append(w.pending, e)
		return
	}
	w.pending[w.pendingHead] = e
	w.pendingHead++
	if w.pendingHead == diskQueueCapacity {
		w.pendingHead = 0
	}
}

func (w *diskWriter) enqueueOne(e Entry) {
	w.qmu.Lock()
	if w.closed {
		w.qmu.Unlock()
		return
	}
	w.pushPendingLocked(e)
	w.qmu.Unlock()
	w.signal()
}

func (w *diskWriter) enqueueBatch(entries []Entry) {
	w.qmu.Lock()
	if w.closed {
		w.qmu.Unlock()
		return
	}
	for i := range entries {
		w.pushPendingLocked(entries[i])
	}
	w.qmu.Unlock()
	w.signal()
}

func (w *diskWriter) flush() {
	ch := make(chan struct{})
	w.qmu.Lock()
	if w.closed {
		w.qmu.Unlock()
		<-w.done
		return
	}
	w.flushReq = append(w.flushReq, ch)
	w.qmu.Unlock()
	w.signal()
	select {
	case <-ch:
	case <-w.done:
	}
}

func (w *diskWriter) clear() {
	ch := make(chan struct{})
	w.qmu.Lock()
	if w.closed {
		w.qmu.Unlock()
		<-w.done
		w.qmu.Lock()
		_ = os.Remove(w.path)
		_ = os.Remove(w.path + ".1")
		w.qmu.Unlock()
		return
	}
	clear(w.pending)
	w.pending = w.pending[:0]
	w.pendingHead = 0
	w.clearReq = append(w.clearReq, ch)
	w.qmu.Unlock()
	w.signal()
	select {
	case <-ch:
	case <-w.done:
	}
}

func (w *diskWriter) close() error {
	w.qmu.Lock()
	if !w.closed {
		w.closed = true
		w.qmu.Unlock()
		w.signal()
	} else {
		w.qmu.Unlock()
	}
	<-w.done
	return w.closeErr
}

func (w *diskWriter) run() {
	defer close(w.done)
	ticker := time.NewTicker(diskFlushInterval)
	defer ticker.Stop()

	batch := make([]Entry, 0, 64)
	for {
		select {
		case <-w.notify:
			if w.step(&batch) {
				return
			}
		case <-ticker.C:
			w.flushBuffered()
		}
	}
}

func (w *diskWriter) step(batch *[]Entry) bool {
	w.qmu.Lock()
	clearWaiters := w.clearReq
	w.clearReq = nil
	flushWaiters := w.flushReq
	w.flushReq = nil
	closed := w.closed
	if len(w.pending) > 0 {
		if w.pendingHead == 0 {
			*batch, w.pending = w.pending, (*batch)[:0]
		} else {
			*batch = append((*batch)[:0], w.pending[w.pendingHead:]...)
			*batch = append(*batch, w.pending[:w.pendingHead]...)
			clear(w.pending)
			w.pending = w.pending[:0]
			w.pendingHead = 0
		}
	}
	w.qmu.Unlock()

	if len(clearWaiters) > 0 {
		w.clearFiles()
		for _, ch := range clearWaiters {
			close(ch)
		}
	}

	if len(*batch) > 0 {
		w.writeBatch(*batch)
		clear(*batch)
		*batch = (*batch)[:0]
	}

	if len(flushWaiters) > 0 || closed {
		w.flushBuffered()
		for _, ch := range flushWaiters {
			close(ch)
		}
	}

	if closed {
		w.closeErr = w.closeFile()
		return true
	}
	return false
}

func (w *diskWriter) ensureOpen() error {
	if w.file != nil {
		return nil
	}
	if !w.dirReady {
		if err := os.MkdirAll(filepath.Dir(w.path), 0o700); err != nil {
			return err
		}
		w.dirReady = true
	}
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		if mkErr := os.MkdirAll(filepath.Dir(w.path), 0o700); mkErr != nil {
			return mkErr
		}
		f, err = os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	}
	if err != nil {
		return err
	}
	if info, serr := f.Stat(); serr == nil {
		w.writtenBytes = info.Size()
	} else {
		w.writtenBytes = 0
	}
	w.file = f
	if w.bw == nil {
		w.bw = bufio.NewWriterSize(f, diskBufSize)
	} else {
		w.bw.Reset(f)
	}
	return nil
}

func (w *diskWriter) writeBatch(batch []Entry) {
	if err := w.ensureOpen(); err != nil {
		return
	}
	for i := range batch {
		if w.maxFileBytes > 0 && w.writtenBytes >= w.maxFileBytes {
			if err := w.rotate(); err != nil {
				return
			}
		}
		w.encBuf.Reset()
		if err := w.enc.Encode(&batch[i]); err != nil {
			continue
		}
		n, err := w.bw.Write(w.encBuf.Bytes())
		if err != nil {
			_ = w.closeFile()
			return
		}
		w.writtenBytes += int64(n)
	}
	if w.bw != nil && w.bw.Buffered() >= diskFlushThreshold {
		w.flushBuffered()
	}
}

func (w *diskWriter) rotate() error {
	if w.bw != nil {
		_ = w.bw.Flush()
	}
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	_ = os.Remove(w.path + ".1")
	_ = os.Rename(w.path, w.path+".1")
	w.writtenBytes = 0
	return w.ensureOpen()
}

func (w *diskWriter) flushBuffered() {
	if w.bw == nil || w.file == nil {
		return
	}
	if w.bw.Buffered() > 0 {
		if err := w.bw.Flush(); err != nil {
			_ = w.closeFile()
		}
	}
}

func (w *diskWriter) clearFiles() {
	if w.file != nil {
		// Discard buffered bytes from before Clear without flushing them.
		_ = w.file.Close()
		w.file = nil
	}
	if w.bw != nil {
		w.bw.Reset(nil)
	}
	_ = os.Remove(w.path)
	_ = os.Remove(w.path + ".1")
	w.writtenBytes = 0
}

func (w *diskWriter) closeFile() error {
	var firstErr error
	if w.bw != nil && w.file != nil && w.bw.Buffered() > 0 {
		if err := w.bw.Flush(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if w.file != nil {
		if err := w.file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		w.file = nil
	}
	if w.bw != nil {
		w.bw.Reset(nil)
	}
	return firstErr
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
	if ts <= 0 {
		ts = nowMs
	}
	cat := strings.ToLower(strings.TrimSpace(raw.Category))
	cat = cmp.Or(cat, "general")
	cat = truncateStr(cat, 32)
	msg := redactSensitiveText(strings.TrimSpace(raw.Message))
	msg = truncateStr(msg, MaxMessageBytes)
	var fields map[string]string
	if nFields := len(raw.Fields); nFields > 0 {
		fields = make(map[string]string, min(nFields, MaxFieldsPerEntry))
		if nFields <= MaxFieldsPerEntry {
			for k, v := range raw.Fields {
				cleanKey := truncateStr(strings.TrimSpace(k), MaxFieldKeyBytes)
				if cleanKey == "" {
					continue
				}
				if isSensitiveKey(cleanKey) {
					fields[cleanKey] = "[redacted]"
					continue
				}
				val := redactSensitiveText(strings.TrimSpace(v))
				fields[cleanKey] = truncateStr(val, MaxFieldValBytes)
			}
		} else {
			keys := make([]string, 0, nFields)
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
		}
		if len(fields) == 0 {
			fields = nil
		}
	}
	return Entry{
		TS:         ts,
		Level:      NormalizeLevel(raw.Level),
		Source:     NormalizeSource(raw.Source),
		SourceID:   truncateStr(strings.TrimSpace(raw.SourceID), 64),
		SourceName: truncateStr(strings.TrimSpace(raw.SourceName), 64),
		Category:   cat,
		Message:    msg,
		Fields:     fields,
	}
}

func isSensitiveKey(k string) bool {
	for _, needle := range sensitiveKeyNeedles {
		if containsFoldASCII(k, needle) {
			return true
		}
	}
	if !containsFoldASCII(k, "token") {
		return false
	}
	if !hasSuffixFoldASCII(k, "tokens") {
		return true
	}
	for _, authNeedle := range sensitiveTokenAuthNeedles {
		if containsFoldASCII(k, authNeedle) {
			return true
		}
	}
	return false
}

func redactSensitiveText(s string) string {
	if len(s) < 15 || !containsFoldASCII(s, "bearer") {
		return s
	}
	return bearerRedactRe.ReplaceAllString(s, "${1}[redacted]")
}

func truncateStr(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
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

func matchesQuery(e *Entry, lowerQ string, qASCII bool) bool {
	if containsFold(e.Message, lowerQ, qASCII) ||
		containsFold(e.Category, lowerQ, qASCII) ||
		containsFold(e.Source, lowerQ, qASCII) ||
		containsFold(e.SourceID, lowerQ, qASCII) ||
		containsFold(e.SourceName, lowerQ, qASCII) {
		return true
	}
	for k, v := range e.Fields {
		if containsFold(k, lowerQ, qASCII) || containsFold(v, lowerQ, qASCII) {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func containsFold(s, lowerQ string, qASCII bool) bool {
	if qASCII && isASCII(s) {
		return containsFoldASCII(s, lowerQ)
	}
	return strings.Contains(strings.ToLower(s), lowerQ)
}

func containsFoldASCII(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lowerNeedle[0]
	firstUpper := first
	if first >= 'a' && first <= 'z' {
		firstUpper = first - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != first && c != firstUpper {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			sc := s[i+j]
			if sc >= 'A' && sc <= 'Z' {
				sc += 'a' - 'A'
			}
			if sc != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func hasSuffixFoldASCII(s, lowerSuffix string) bool {
	n := len(lowerSuffix)
	if len(s) < n {
		return false
	}
	off := len(s) - n
	for i := 0; i < n; i++ {
		sc := s[off+i]
		if sc >= 'A' && sc <= 'Z' {
			sc += 'a' - 'A'
		}
		if sc != lowerSuffix[i] {
			return false
		}
	}
	return true
}
