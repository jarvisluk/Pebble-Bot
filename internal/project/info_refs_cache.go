package project

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultInfoRefsCacheMaxEntries = 64
	infoRefsGzipMinBytes           = 1024
	maxInfoRefsTrackedLooseFiles   = 8192
	infoRefsSubprocessTimeout      = 30 * time.Second
)

type infoRefsCacheKey struct {
	mirrorPath  string
	service     string
	gitProtocol string
}

type bareRefsStatTracker struct {
	headPath     string
	headInfo     os.FileInfo
	headMTime    int64
	headSize     int64
	configPath   string
	configInfo   os.FileInfo
	configExists bool
	configMTime  int64
	configSize   int64
	packedPath   string
	packedInfo   os.FileInfo
	packedExists bool
	packedMTime  int64
	packedSize   int64
	dirChecks    []refsDirCheck
	fileChecks   []refsFileCheck
	trackable    bool
}

func captureBareRefsStatTracker(mirrorPath string) *bareRefsStatTracker {
	commonDir := resolveCommonDirFast(mirrorPath)
	reftablePath := filepath.Join(commonDir, "reftable")
	if _, err := os.Stat(reftablePath); err == nil {
		return nil
	}
	headPath := filepath.Join(mirrorPath, "HEAD")
	headInfo, err := os.Stat(headPath)
	if err != nil || headInfo.IsDir() {
		return nil
	}
	t := &bareRefsStatTracker{
		headPath:   headPath,
		headInfo:   headInfo,
		headMTime:  headInfo.ModTime().UnixNano(),
		headSize:   headInfo.Size(),
		configPath: filepath.Join(commonDir, "config"),
		packedPath: filepath.Join(commonDir, "packed-refs"),
		trackable:  true,
	}
	t.dirChecks = append(t.dirChecks, refsDirCheck{path: reftablePath, exists: false})

	if fi, serr := os.Stat(t.configPath); serr == nil {
		if fi.IsDir() {
			return nil
		}
		t.configExists = true
		t.configInfo = fi
		t.configMTime = fi.ModTime().UnixNano()
		t.configSize = fi.Size()
	} else if !os.IsNotExist(serr) {
		return nil
	}

	if fi, serr := os.Stat(t.packedPath); serr == nil {
		if fi.IsDir() {
			return nil
		}
		t.packedExists = true
		t.packedInfo = fi
		t.packedMTime = fi.ModTime().UnixNano()
		t.packedSize = fi.Size()
	} else if !os.IsNotExist(serr) {
		return nil
	}

	refsRoot := filepath.Join(commonDir, "refs")
	rootInfo, serr := os.Stat(refsRoot)
	if serr != nil {
		if os.IsNotExist(serr) {
			t.dirChecks = append(t.dirChecks, refsDirCheck{path: refsRoot, exists: false})
			return t
		}
		return nil
	}
	if !rootInfo.IsDir() {
		return nil
	}
	t.dirChecks = append(t.dirChecks, refsDirCheck{
		path:      refsRoot,
		exists:    true,
		mtimeNano: rootInfo.ModTime().UnixNano(),
	})

	stagingRoot := filepath.Join(refsRoot, "pebble-staging")
	walkErr := filepath.WalkDir(refsRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				t.trackable = false
				return fs.SkipAll
			}
			t.trackable = false
			return err
		}
		if d.IsDir() {
			if p == stagingRoot {
				return filepath.SkipDir
			}
			if p != refsRoot {
				fi, ierr := d.Info()
				if ierr != nil {
					t.trackable = false
					return fs.SkipAll
				}
				t.dirChecks = append(t.dirChecks, refsDirCheck{
					path:      p,
					exists:    true,
					mtimeNano: fi.ModTime().UnixNano(),
				})
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".lock") {
			return nil
		}
		if len(t.fileChecks) >= maxInfoRefsTrackedLooseFiles {
			t.trackable = false
			return fs.SkipAll
		}
		fi, ierr := d.Info()
		if ierr != nil {
			t.trackable = false
			return fs.SkipAll
		}
		t.fileChecks = append(t.fileChecks, refsFileCheck{
			path:      p,
			info:      fi,
			mtimeNano: fi.ModTime().UnixNano(),
			size:      fi.Size(),
		})
		return nil
	})
	if walkErr != nil || !t.trackable {
		return nil
	}
	return t
}

func (t *bareRefsStatTracker) isValid() bool {
	if t == nil || !t.trackable {
		return false
	}
	if fi, err := os.Stat(t.headPath); err != nil || fi.IsDir() || !os.SameFile(t.headInfo, fi) || fi.ModTime().UnixNano() != t.headMTime || fi.Size() != t.headSize {
		return false
	}
	if fi, err := os.Stat(t.configPath); err != nil {
		if !os.IsNotExist(err) || t.configExists {
			return false
		}
	} else {
		if !t.configExists || fi.IsDir() || !os.SameFile(t.configInfo, fi) || fi.ModTime().UnixNano() != t.configMTime || fi.Size() != t.configSize {
			return false
		}
	}
	if fi, err := os.Stat(t.packedPath); err != nil {
		if !os.IsNotExist(err) || t.packedExists {
			return false
		}
	} else {
		if !t.packedExists || fi.IsDir() || !os.SameFile(t.packedInfo, fi) || fi.ModTime().UnixNano() != t.packedMTime || fi.Size() != t.packedSize {
			return false
		}
	}
	for i := range t.dirChecks {
		dc := &t.dirChecks[i]
		fi, err := os.Stat(dc.path)
		if err != nil {
			if !os.IsNotExist(err) || dc.exists {
				return false
			}
			continue
		}
		if !dc.exists || !fi.IsDir() || fi.ModTime().UnixNano() != dc.mtimeNano {
			return false
		}
	}
	for i := range t.fileChecks {
		fc := &t.fileChecks[i]
		fi, err := os.Stat(fc.path)
		if err != nil || fi.IsDir() || !os.SameFile(fc.info, fi) || fi.ModTime().UnixNano() != fc.mtimeNano || fi.Size() != fc.size {
			return false
		}
	}
	return true
}

type infoRefsCacheEntry struct {
	key         infoRefsCacheKey
	mirrorEpoch uint64
	tracker     *bareRefsStatTracker
	raw         []byte
	etag        string
	lastUsed    atomic.Int64

	gzOnce   sync.Once
	gz       []byte
	gzUseful bool
}

func newInfoRefsCacheEntry(key infoRefsCacheKey, mirrorEpoch uint64, tracker *bareRefsStatTracker, raw []byte) *infoRefsCacheEntry {
	sum := sha256.Sum256(raw)
	return &infoRefsCacheEntry{
		key:         key,
		mirrorEpoch: mirrorEpoch,
		tracker:     tracker,
		raw:         raw,
		etag:        fmt.Sprintf("\"%x\"", sum[:16]),
	}
}

func (e *infoRefsCacheEntry) gzipPayload() ([]byte, bool) {
	if len(e.raw) < infoRefsGzipMinBytes {
		return nil, false
	}
	e.gzOnce.Do(func() {
		var buf bytes.Buffer
		buf.Grow(len(e.raw) / 3)
		gzw, err := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
		if err != nil {
			return
		}
		if _, err := gzw.Write(e.raw); err != nil {
			_ = gzw.Close()
			return
		}
		if err := gzw.Close(); err != nil {
			return
		}
		if buf.Len() > 0 && buf.Len() < len(e.raw) {
			e.gz = buf.Bytes()
			e.gzUseful = true
		}
	})
	return e.gz, e.gzUseful
}

type infoRefsFlight struct {
	done  chan struct{}
	entry *infoRefsCacheEntry
	err   error
}

type infoRefsCache struct {
	maxEntries int
	clock      atomic.Int64

	mu           sync.RWMutex
	entries      map[infoRefsCacheKey]*infoRefsCacheEntry
	inFlight     map[infoRefsCacheKey]*infoRefsFlight
	mirrorEpochs map[string]uint64
}

func newInfoRefsCache(maxEntries int) *infoRefsCache {
	if maxEntries <= 0 {
		maxEntries = defaultInfoRefsCacheMaxEntries
	}
	return &infoRefsCache{
		maxEntries:   maxEntries,
		entries:      make(map[infoRefsCacheKey]*infoRefsCacheEntry),
		inFlight:     make(map[infoRefsCacheKey]*infoRefsFlight),
		mirrorEpochs: make(map[string]uint64),
	}
}

func (c *infoRefsCache) Invalidate(mirrorPath string) {
	if c == nil {
		return
	}
	clean := filepath.Clean(mirrorPath)
	c.mu.Lock()
	c.mirrorEpochs[clean]++
	for k := range c.entries {
		if k.mirrorPath == clean {
			delete(c.entries, k)
		}
	}
	for k := range c.inFlight {
		if k.mirrorPath == clean {
			delete(c.inFlight, k)
		}
	}
	c.mu.Unlock()
}

func (c *infoRefsCache) GetOrLoad(
	ctx context.Context,
	mirrorPath, service, gitProtocol string,
	externalEpoch func() uint64,
	loader func(context.Context) ([]byte, error),
) (*infoRefsCacheEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cleanMirror := filepath.Clean(mirrorPath)
	key := infoRefsCacheKey{
		mirrorPath:  cleanMirror,
		service:     service,
		gitProtocol: gitProtocol,
	}
	curExtEpoch := uint64(0)
	if externalEpoch != nil {
		curExtEpoch = externalEpoch()
	}

	// Fast path: check cached entry under read lock without holding lock across os.Stat calls.
	c.mu.RLock()
	ent := c.entries[key]
	localEpoch := c.mirrorEpochs[cleanMirror]
	c.mu.RUnlock()

	if ent != nil && ent.mirrorEpoch == curExtEpoch && ent.tracker.isValid() {
		ent.lastUsed.Store(c.clock.Add(1))
		return ent, nil
	}

	// Slow path: coalesce concurrent cold/stale loads per key via singleflight.
	c.mu.Lock()
	if ent2 := c.entries[key]; ent2 != nil && ent2 != ent && ent2.mirrorEpoch == curExtEpoch {
		c.mu.Unlock()
		if ent2.tracker.isValid() {
			ent2.lastUsed.Store(c.clock.Add(1))
			return ent2, nil
		}
		c.mu.Lock()
	}
	if flight, ok := c.inFlight[key]; ok {
		c.mu.Unlock()
		select {
		case <-flight.done:
			return flight.entry, flight.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	flight := &infoRefsFlight{done: make(chan struct{})}
	c.inFlight[key] = flight
	localEpoch = c.mirrorEpochs[cleanMirror]
	c.mu.Unlock()

	// Snapshot filesystem stat fingerprint BEFORE spawning git so any concurrent
	// write during git execution invalidates the snapshot and prevents caching stale refs.
	tracker := captureBareRefsStatTracker(cleanMirror)

	loadCtx, cancel := context.WithTimeout(context.Background(), infoRefsSubprocessTimeout)
	raw, loadErr := loader(loadCtx)
	cancel()

	var loaded *infoRefsCacheEntry
	if loadErr == nil {
		loaded = newInfoRefsCacheEntry(key, curExtEpoch, tracker, raw)
		loaded.lastUsed.Store(c.clock.Add(1))
	}

	flight.entry = loaded
	flight.err = loadErr

	// Verify no mutation occurred while git was running before storing in cache.
	canStore := loadErr == nil && tracker != nil && tracker.isValid()
	if canStore && externalEpoch != nil && externalEpoch() != curExtEpoch {
		canStore = false
	}

	c.mu.Lock()
	if canStore && c.mirrorEpochs[cleanMirror] == localEpoch {
		if _, exists := c.entries[key]; !exists && len(c.entries) >= c.maxEntries {
			c.evictOneLocked()
		}
		c.entries[key] = loaded
	}
	if c.inFlight[key] == flight {
		delete(c.inFlight, key)
	}
	close(flight.done)
	c.mu.Unlock()

	return loaded, loadErr
}

func (c *infoRefsCache) evictOneLocked() {
	var oldestKey infoRefsCacheKey
	var oldestTick int64
	first := true
	for k, v := range c.entries {
		tick := v.lastUsed.Load()
		if first || tick < oldestTick {
			oldestKey = k
			oldestTick = tick
			first = false
		}
	}
	if !first {
		delete(c.entries, oldestKey)
	}
}

func clientAcceptsGzip(r *http.Request) bool {
	for _, header := range r.Header.Values("Accept-Encoding") {
		for _, part := range strings.Split(header, ",") {
			token, params, _ := strings.Cut(strings.TrimSpace(part), ";")
			if !strings.EqualFold(strings.TrimSpace(token), "gzip") {
				continue
			}
			if params == "" {
				return true
			}
			qZero := false
			for _, p := range strings.Split(params, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if q, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && q <= 0 {
						qZero = true
					}
				}
			}
			if !qZero {
				return true
			}
		}
	}
	return false
}

func etagMatches(ifNoneMatch, etag string) bool {
	if strings.TrimSpace(ifNoneMatch) == "" || etag == "" {
		return false
	}
	normTarget := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, part := range strings.Split(ifNoneMatch, ",") {
		cand := strings.TrimSpace(part)
		if cand == "*" {
			return true
		}
		cand = strings.TrimPrefix(cand, "W/")
		if cand == normTarget {
			return true
		}
	}
	return false
}

func writeInfoRefsResponse(w http.ResponseWriter, r *http.Request, service string, entry *infoRefsCacheEntry) {
	h := w.Header()
	h.Set("Content-Type", fmt.Sprintf("application/x-%s-advertisement", service))
	h.Set("Cache-Control", "no-cache")
	h.Set("Vary", "Accept-Encoding")
	if entry.etag != "" {
		h.Set("ETag", entry.etag)
		if etagMatches(r.Header.Get("If-None-Match"), entry.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if clientAcceptsGzip(r) {
		if gz, ok := entry.gzipPayload(); ok {
			h.Set("Content-Encoding", "gzip")
			h.Set("Content-Length", strconv.Itoa(len(gz)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(gz)
			return
		}
	}
	h.Set("Content-Length", strconv.Itoa(len(entry.raw)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(entry.raw)
}
