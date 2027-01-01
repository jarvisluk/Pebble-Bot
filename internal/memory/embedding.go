package memory

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const defaultEmbeddingTimeout, localEmbeddingTimeout, embeddingBatchSize, queryCacheMaxEntries, queryCacheTTL, defaultEmbedMaxInputRunes = 15 * time.Second, 60 * time.Second, 32, 64, 5 * time.Minute, 4000

const (
	maxEmbeddingRespBytes    = 16 * 1024 * 1024
	pooledEmbeddingBufMaxCap = 2 * 1024 * 1024
)

var embedBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 8192))
	},
}

func getEmbedBuf() *bytes.Buffer {
	buf := embedBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

func putEmbedBuf(buf *bytes.Buffer) {
	if buf == nil || buf.Cap() > pooledEmbeddingBufMaxCap {
		return
	}
	buf.Reset()
	embedBufPool.Put(buf)
}

type embeddingRequestPayload struct {
	Model      string   `json:"model"`
	Input      []string `json:"input"`
	Dimensions int      `json:"dimensions,omitempty"`
}

type embeddingResponseItem struct {
	Index     int       `json:"index"`
	Embedding []float32 `json:"embedding"`
}

type embeddingResponsePayload struct {
	Data []embeddingResponseItem `json:"data"`
}

type EmbeddingCacheStatsSnapshot struct {
	Hits      int64 `json:"hits"`
	Misses    int64 `json:"misses"`
	Evictions int64 `json:"evictions"`
}

type cachedQueryVec struct {
	vec       []float32
	expiresAt time.Time
}
type EmbeddingClient struct {
	cfg            EmbeddingConfig
	endpoint       string
	endpointLease  func(ctx context.Context) (string, func(), error)
	warmCheck      func() bool
	warmAsync      func()
	customEmbed    func(ctx context.Context, model string, inputs []string) ([][]float32, error)
	readyFn        func() bool
	httpClient     *http.Client
	maxInputRunes  int
	cacheMu        sync.Mutex
	cache          map[string]cachedQueryVec
	cacheHits      atomic.Int64
	cacheMisses    atomic.Int64
	cacheEvictions atomic.Int64
}

func NewEmbeddingClient(cfg EmbeddingConfig) *EmbeddingClient {
	timeout := defaultEmbeddingTimeout
	zzIf(cfg.TimeoutSec > 0, func() { timeout = time.Duration(cfg.TimeoutSec) * time.Second })
	return &EmbeddingClient{cfg: cfg, endpoint: normalizeEmbeddingEndpoint(cfg.BaseURL), httpClient: &http.Client{Timeout: timeout}, maxInputRunes: defaultEmbedMaxInputRunes, cache: make(map[string]cachedQueryVec)}
}
func NewLocalEmbeddingClient(mgr *LocalLlamaManager, cfg EmbeddingConfig) *EmbeddingClient {
	preset, ok := FindLocalEmbedPreset(cfg.LocalModel)
	modelID, maxRunes := strings.TrimSpace(cfg.LocalModel), defaultEmbedMaxInputRunes
	if ok {
		if modelID = preset.ID; preset.ContextLen > 0 {
			maxRunes = (preset.ContextLen * 3) / 5
			maxRunes = max(maxRunes, 512)
		}
	}
	cfg.Provider, cfg.LocalModel, cfg.Model, cfg.APIKey = EmbedProviderLocal, modelID, modelID, ""
	timeout := localEmbeddingTimeout
	zzIf(cfg.TimeoutSec > 0, func() { timeout = time.Duration(cfg.TimeoutSec) * time.Second })
	return &EmbeddingClient{
		cfg: cfg, httpClient: &http.Client{Timeout: timeout}, maxInputRunes: maxRunes, cache: make(map[string]cachedQueryVec),
		readyFn: func() bool {
			return cfg.Enabled && ok && mgr != nil && mgr.IsModelInstalled(modelID)
		},
		warmCheck: func() bool {
			return ok && mgr != nil && mgr.IsModelRunning(modelID)
		},
		warmAsync: func() {
			if ok && mgr != nil {
				mgr.WarmAsync(modelID)
			}
		},
		endpointLease: func(ctx context.Context) (string, func(), error) {
			if !ok || mgr == nil {
				return "", nil, ErrLocalEmbedNotReady
			}
			base, release, err := mgr.AcquireEndpoint(ctx, modelID)
			if err != nil {
				return "", nil, err
			}
			return normalizeEmbeddingEndpoint(base), release, nil
		},
	}
}
func NewRoutedEmbeddingClient(cfg EmbeddingConfig, readyFn func() bool, embedFn func(ctx context.Context, model string, inputs []string) ([][]float32, error)) *EmbeddingClient {
	modelID := strings.TrimSpace(cfg.Model)
	zzIf(modelID == "", func() { modelID = strings.TrimSpace(cfg.LocalModel) })
	maxRunes := defaultEmbedMaxInputRunes
	if preset, ok := FindLocalEmbedPreset(modelID); ok {
		if modelID = preset.ID; preset.ContextLen > 0 {
			maxRunes = (preset.ContextLen * 3) / 5
			maxRunes = max(maxRunes, 512)
		}
	}
	cfg.Model, cfg.LocalModel = modelID, modelID
	return &EmbeddingClient{cfg: cfg, customEmbed: embedFn, readyFn: readyFn, maxInputRunes: maxRunes, cache: make(map[string]cachedQueryVec)}
}
func normalizeEmbeddingEndpoint(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if u == "" {
		return ""
	}
	if strings.HasSuffix(u, "/embeddings") {
		return u
	}
	if strings.HasSuffix(u, "/v1") {
		return u + "/embeddings"
	}
	return u + "/v1/embeddings"
}
func (c *EmbeddingClient) Model() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.cfg.Model)
}
func (c *EmbeddingClient) Ready() bool {
	if c == nil {
		return false
	}
	if c.readyFn != nil {
		return c.readyFn()
	}
	return c.cfg.Enabled && c.endpoint != "" && c.Model() != ""
}
func truncateEmbedInput(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	count := 0
	for i := 0; i < len(s); {
		if count == maxRunes {
			return s[:i]
		}
		if s[i] < utf8.RuneSelf {
			i++
		} else {
			_, sz := utf8.DecodeRuneInString(s[i:])
			i += sz
		}
		count++
	}
	return s
}
func (c *EmbeddingClient) Embed(ctx context.Context, inputs []string) ([][]float32, error) {
	if !c.Ready() {
		return nil, fmt.Errorf("embedding client is not configured")
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	reqInputs := inputs
	if c.maxInputRunes > 0 {
		for i, in := range inputs {
			if truncated := truncateEmbedInput(in, c.maxInputRunes); len(truncated) != len(in) {
				zzIf(&reqInputs[0] == &inputs[0], func() { reqInputs = append([]string(nil), inputs...) })
				reqInputs[i] = truncated
			}
		}
	}
	if c.customEmbed != nil {
		return c.customEmbed(ctx, c.Model(), reqInputs)
	}
	endpoint := c.endpoint
	if c.endpointLease != nil {
		var release func()
		var err error
		if endpoint, release, err = c.endpointLease(ctx); err != nil {
			return nil, err
		}
		if release != nil {
			defer release()
		}
	}
	payload := embeddingRequestPayload{Model: c.Model(), Input: reqInputs}
	if c.cfg.Dimensions > 0 {
		payload.Dimensions = c.cfg.Dimensions
	}
	reqBuf := getEmbedBuf()
	defer putEmbedBuf(reqBuf)
	enc := json.NewEncoder(reqBuf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(&payload); err != nil {
		return nil, err
	}
	reqBytes := bytes.TrimSuffix(reqBuf.Bytes(), []byte{'\n'})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(c.cfg.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embedding request failed: %w", err)
	}
	defer resp.Body.Close()
	respBuf := getEmbedBuf()
	defer putEmbedBuf(respBuf)
	if resp.ContentLength > 0 && resp.ContentLength <= maxEmbeddingRespBytes {
		respBuf.Grow(int(resp.ContentLength))
	}
	if _, err := io.Copy(respBuf, io.LimitReader(resp.Body, maxEmbeddingRespBytes)); err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("embedding endpoint returned HTTP %d", resp.StatusCode)
	}
	var parsed embeddingResponsePayload
	if err := json.Unmarshal(respBuf.Bytes(), &parsed); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(parsed.Data) != len(inputs) {
		return nil, fmt.Errorf("embedding count mismatch: got %d, want %d", len(parsed.Data), len(inputs))
	}
	sorted := true
	for i := 1; i < len(parsed.Data); i++ {
		if parsed.Data[i].Index < parsed.Data[i-1].Index {
			sorted = false
			break
		}
	}
	if !sorted {
		sort.SliceStable(parsed.Data, func(i, j int) bool { return parsed.Data[i].Index < parsed.Data[j].Index })
	}
	out := make([][]float32, len(parsed.Data))
	for i, d := range parsed.Data {
		out[i] = d.Embedding
	}
	return out, nil
}
func (c *EmbeddingClient) EmbeddingCacheStats() EmbeddingCacheStatsSnapshot {
	if c == nil {
		return EmbeddingCacheStatsSnapshot{}
	}
	return EmbeddingCacheStatsSnapshot{
		Hits:      c.cacheHits.Load(),
		Misses:    c.cacheMisses.Load(),
		Evictions: c.cacheEvictions.Load(),
	}
}
func (s *Store) EmbeddingCacheStats() EmbeddingCacheStatsSnapshot {
	if s == nil {
		return EmbeddingCacheStatsSnapshot{}
	}
	_, client := s.runtimeConfig()
	return client.EmbeddingCacheStats()
}
func (c *EmbeddingClient) EmbedQuery(ctx context.Context, query string) ([]float32, error) {
	key, now := c.Model()+"|"+strings.TrimSpace(query), time.Now()
	c.cacheMu.Lock()
	if hit, ok := c.cache[key]; ok && now.Before(hit.expiresAt) {
		c.cacheMu.Unlock()
		c.cacheHits.Add(1)
		return hit.vec, nil
	}
	c.cacheMu.Unlock()
	if c.warmCheck != nil && !c.warmCheck() {
		if c.warmAsync != nil {
			c.warmAsync()
		}
		return nil, ErrLocalEmbedWarming
	}
	c.cacheMisses.Add(1)
	vecs, err := c.Embed(ctx, []string{query})
	if err != nil {
		return nil, err
	}
	if len(vecs) == 0 {
		return nil, fmt.Errorf("empty embedding response")
	}
	c.cacheMu.Lock()
	if len(c.cache) >= queryCacheMaxEntries {
		var evicted int64
		for k, v := range c.cache {
			if now.After(v.expiresAt) {
				delete(c.cache, k)
				evicted++
			}
		}
		if len(c.cache) >= queryCacheMaxEntries {
			evicted += int64(len(c.cache))
			c.cache = make(map[string]cachedQueryVec)
		}
		if evicted > 0 {
			c.cacheEvictions.Add(evicted)
		}
	}
	c.cache[key] = cachedQueryVec{vec: vecs[0], expiresAt: now.Add(queryCacheTTL)}
	c.cacheMu.Unlock()
	return vecs[0], nil
}
func EncodeFloat32s(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	return encodeFloat32sInto(vec, make([]byte, len(vec)*4))
}
func encodeFloat32sInto(vec []float32, dst []byte) []byte {
	if len(vec) == 0 {
		return nil
	}
	need := len(vec) * 4
	if cap(dst) < need {
		dst = make([]byte, need)
	} else {
		dst = dst[:need]
	}
	for i, v := range vec {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
	}
	return dst
}
func DecodeFloat32s(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	n := len(b) / 4
	out := make([]float32, n)
	decodeFloat32sInto(b, out)
	return out
}

func decodeFloat32sInto(b []byte, out []float32) {
	n := len(out)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
}

// float32Slab packs read-only embedding vectors into contiguous 64K-float chunks
// so cache loads avoid one heap allocation per vector row.
type float32Slab struct {
	buf []float32
}

const float32SlabChunkCap = 65536

func (s *float32Slab) decode(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	n := len(b) / 4
	if cap(s.buf)-len(s.buf) < n {
		alloc := max(float32SlabChunkCap, n)
		s.buf = make([]float32, 0, alloc)
	}
	off := len(s.buf)
	out := s.buf[off : off+n]
	s.buf = s.buf[:off+n]
	decodeFloat32sInto(b, out)
	return out
}
func vecNorm(v []float32) float64 {
	n := len(v)
	if n == 0 {
		return 0
	}
	var s0, s1, s2, s3 float64
	i := 0
	for ; i+3 < n; i += 4 {
		x0, x1, x2, x3 := float64(v[i]), float64(v[i+1]), float64(v[i+2]), float64(v[i+3])
		s0 += x0 * x0
		s1 += x1 * x1
		s2 += x2 * x2
		s3 += x3 * x3
	}
	sum := (s0 + s1) + (s2 + s3)
	for ; i < n; i++ {
		x := float64(v[i])
		sum += x * x
	}
	if sum == 0 {
		return 0
	}
	return math.Sqrt(sum)
}
func cosineSimilarityBytes(a []float32, normA float64, rawB []byte) (float64, bool) {
	n := len(a)
	if n == 0 || normA == 0 || len(rawB) != n*4 {
		return 0, false
	}
	var d0, d1, d2, d3, b0, b1, b2, b3 float64
	i := 0
	for ; i+3 < n; i += 4 {
		off := i * 4
		fa0 := float64(a[i])
		fb0 := float64(math.Float32frombits(binary.LittleEndian.Uint32(rawB[off:])))
		fa1 := float64(a[i+1])
		fb1 := float64(math.Float32frombits(binary.LittleEndian.Uint32(rawB[off+4:])))
		fa2 := float64(a[i+2])
		fb2 := float64(math.Float32frombits(binary.LittleEndian.Uint32(rawB[off+8:])))
		fa3 := float64(a[i+3])
		fb3 := float64(math.Float32frombits(binary.LittleEndian.Uint32(rawB[off+12:])))
		d0 += fa0 * fb0
		b0 += fb0 * fb0
		d1 += fa1 * fb1
		b1 += fb1 * fb1
		d2 += fa2 * fb2
		b2 += fb2 * fb2
		d3 += fa3 * fb3
		b3 += fb3 * fb3
	}
	dot, normBSq := (d0+d1)+(d2+d3), (b0+b1)+(b2+b3)
	for ; i < n; i++ {
		fa := float64(a[i])
		fb := float64(math.Float32frombits(binary.LittleEndian.Uint32(rawB[i*4:])))
		dot += fa * fb
		normBSq += fb * fb
	}
	if normBSq == 0 {
		return 0, true
	}
	return dot / (normA * math.Sqrt(normBSq)), true
}
func cosineSimilarityWithNorms(a []float32, normA float64, b []float32, normB float64) float64 {
	n := len(a)
	if n == 0 || n != len(b) || normA == 0 || normB == 0 {
		return 0
	}
	_ = b[n-1]
	var d0, d1, d2, d3 float64
	i := 0
	for ; i+3 < n; i += 4 {
		d0 += float64(a[i]) * float64(b[i])
		d1 += float64(a[i+1]) * float64(b[i+1])
		d2 += float64(a[i+2]) * float64(b[i+2])
		d3 += float64(a[i+3]) * float64(b[i+3])
	}
	dot := (d0 + d1) + (d2 + d3)
	for ; i < n; i++ {
		dot += float64(a[i]) * float64(b[i])
	}
	return dot / (normA * normB)
}
func CosineSimilarity(a, b []float32) float64 {
	n := len(a)
	if n == 0 || n != len(b) {
		return 0
	}
	_ = b[n-1]
	var d0, d1, d2, d3, a0, a1, a2, a3, b0, b1, b2, b3 float64
	i := 0
	for ; i+3 < n; i += 4 {
		fa0, fb0, fa1, fb1, fa2, fb2, fa3, fb3 := float64(a[i]), float64(b[i]), float64(a[i+1]), float64(b[i+1]), float64(a[i+2]), float64(b[i+2]), float64(a[i+3]), float64(b[i+3])
		d0 += fa0 * fb0
		a0 += fa0 * fa0
		b0 += fb0 * fb0
		d1 += fa1 * fb1
		a1 += fa1 * fa1
		b1 += fb1 * fb1
		d2 += fa2 * fb2
		a2 += fa2 * fa2
		b2 += fb2 * fb2
		d3 += fa3 * fb3
		a3 += fa3 * fa3
		b3 += fb3 * fb3
	}
	dot, normA, normB := (d0+d1)+(d2+d3), (a0+a1)+(a2+a3), (b0+b1)+(b2+b3)
	for ; i < n; i++ {
		fa, fb := float64(a[i]), float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

type cachedDocMeta struct {
	docID, docType, scope, botID, projectID, kind, status string
	pin                                                   bool
	createdAt, updatedAt                                  string
	recencyTime                                           time.Time
	hasRecencyTime                                        bool
	tags                                                  []string
	chunkStart, chunkEnd                                  int
}
type cachedChunkVec struct {
	chunkID string
	vec     []float32
	norm    float64
}
type vecCacheSnapshot struct {
	model      string
	docs       []cachedDocMeta
	chunks     []cachedChunkVec
	hasPending bool
}
type countBucket struct {
	docType, scope, botID, projectID, status string
	count                                    int
}
type metaCacheSnapshot struct {
	buckets                    []countBucket
	totalDocs                  int
	totalChunks, embeddedTotal int
	embeddedByMod              map[string]int
	recentDreams               []DreamRecord
}

func (s *Store) invalidateVecCache() {
	if s == nil {
		return
	}
	s.vecCacheMu.Lock()
	s.vecCacheGen++
	s.embedCacheGen++
	s.searchCacheGen++
	s.vecCache, s.metaCache = nil, nil
	s.sessionVecGen++
	s.sessionVecCache, s.searchCache, s.searchCacheOverflow = nil, nil, false
	s.snapshotCache = nil
	s.indexCache = nil
	s.vecCacheMu.Unlock()
	if stats := s.searchCacheStats(); stats != nil {
		stats.invalidations.Add(1)
	}
}
func (s *Store) invalidateEmbeddingCache() {
	if s == nil {
		return
	}
	s.vecCacheMu.Lock()
	s.embedCacheGen++
	s.vecCache, s.metaCache = nil, nil
	s.vecCacheMu.Unlock()
}
func (s *Store) getOrLoadMetaCache(ctx context.Context) (*metaCacheSnapshot, error) {
	if s == nil || s.readerDB() == nil {
		return nil, nil
	}
	s.vecCacheMu.RLock()
	if s.metaCache != nil {
		snap := s.metaCache
		s.vecCacheMu.RUnlock()
		return snap, nil
	}
	gen := s.embedCacheGen
	s.vecCacheMu.RUnlock()
	snap, err := s.loadMetaCacheFromDB(ctx)
	if err != nil {
		return nil, err
	}
	s.vecCacheMu.Lock()
	zzIf(s.embedCacheGen == gen, func() { s.metaCache = snap })
	s.vecCacheMu.Unlock()
	return snap, nil
}
func (s *Store) loadMetaCacheFromDB(ctx context.Context) (*metaCacheSnapshot, error) {
	rdb := s.readerDB()
	if rdb == nil {
		return nil, nil
	}
	rows, err := rdb.QueryContext(
		ctx,
		`
		SELECT doc_type, scope, bot_id, project_id, status, COUNT(*)
		FROM memory_docs
		GROUP BY doc_type, scope, bot_id, project_id, status
	`,
	)
	if err != nil {
		return nil, err
	}
	var buckets []countBucket
	totalDocs := 0
	hasDreams := false
	for rows.Next() {
		var b countBucket
		if rows.Scan(&b.docType, &b.scope, &b.botID, &b.projectID, &b.status, &b.count) == nil {
			buckets = append(buckets, b)
			totalDocs += b.count
			if b.docType == DocTypeDream && b.count > 0 {
				hasDreams = true
			}
		}
	}
	rowsErr := rows.Err()
	if _ = rows.Close(); rowsErr != nil {
		return nil, rowsErr
	}
	totalChunks, embeddedByMod, embeddedTotal := fmtDocCountQuery(rdb, ctx, "memory_chunks"), make(map[string]int), 0
	if embRows, eErr := rdb.QueryContext(ctx, `SELECT model, COUNT(*) FROM memory_embeddings GROUP BY model`); eErr == nil {
		for embRows.Next() {
			var mod string
			var cnt int
			if embRows.Scan(&mod, &cnt) == nil {
				embeddedByMod[mod] = cnt
				embeddedTotal += cnt
			}
		}
		_ = embRows.Close()
	}
	var recentDreams []DreamRecord
	if hasDreams {
		recentDreams = s.listRecentDreams(ctx, 10)
	}
	return &metaCacheSnapshot{buckets: buckets, totalDocs: totalDocs, totalChunks: totalChunks, embeddedTotal: embeddedTotal, embeddedByMod: embeddedByMod, recentDreams: recentDreams}, nil
}
func (s *Store) getOrLoadVecCache(ctx context.Context, model string) (*vecCacheSnapshot, error) {
	if model = strings.TrimSpace(model); s == nil || s.readerDB() == nil || model == "" {
		return nil, nil
	}
	s.vecCacheMu.RLock()
	if s.vecCache != nil && s.vecCache.model == model {
		snap := s.vecCache
		s.vecCacheMu.RUnlock()
		return snap, nil
	}
	gen := s.embedCacheGen
	s.vecCacheMu.RUnlock()
	snap, err := s.loadVecCacheFromDB(ctx, model)
	if err != nil {
		return nil, err
	}
	s.vecCacheMu.Lock()
	zzIf(s.embedCacheGen == gen, func() { s.vecCache = snap })
	s.vecCacheMu.Unlock()
	return snap, nil
}
func (s *Store) loadVecCacheFromDB(ctx context.Context, model string) (*vecCacheSnapshot, error) {
	rdb := s.readerDB()
	if rdb == nil {
		return nil, nil
	}
	rows, err := rdb.QueryContext(
		ctx,
		`
		SELECT c.doc_id, d.doc_type, d.scope, d.bot_id, d.project_id, d.kind, d.status, d.pin,
		       d.created_at, d.updated_at, d.tags_json, e.chunk_id, e.vec
		FROM memory_embeddings e
		JOIN memory_chunks c ON c.chunk_id = e.chunk_id
		JOIN memory_docs d ON d.doc_id = c.doc_id
		WHERE e.model = ?
		ORDER BY c.doc_id ASC, c.chunk_index ASC
	`,
		model,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	docs := make([]cachedDocMeta, 0, 64)
	chunks := make([]cachedChunkVec, 0, 64)
	var slab float32Slab
	var docIDBuf, docTypeBuf, scopeBuf, botIDBuf, projectIDBuf, kindBuf, statusBuf sql.RawBytes
	var createdAtBuf, updatedAtBuf, tagsJSONBuf, vecBlob sql.RawBytes
	var pinInt int
	var chunkID string
	for rows.Next() {
		if err := rows.Scan(&docIDBuf, &docTypeBuf, &scopeBuf, &botIDBuf, &projectIDBuf, &kindBuf, &statusBuf, &pinInt, &createdAtBuf, &updatedAtBuf, &tagsJSONBuf, &chunkID, &vecBlob); err != nil {
			continue
		}
		vec := slab.decode(vecBlob)
		if len(vec) == 0 {
			continue
		}
		chunkIdx := len(chunks)
		chunks = append(chunks, cachedChunkVec{chunkID: chunkID, vec: vec, norm: vecNorm(vec)})
		if len(docs) == 0 || docs[len(docs)-1].docID != string(docIDBuf) {
			tagsJSON := string(tagsJSONBuf)
			var normTags []string
			if rawTags := decodeTagsJSON(tagsJSON); len(rawTags) > 0 {
				normTags = make([]string, 0, len(rawTags))
				for _, t := range rawTags {
					if nt := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#")); nt != "" {
						normTags = append(normTags, nt)
					}
				}
			}
			createdAt := string(createdAtBuf)
			updatedAt := string(updatedAtBuf)
			recTime, hasRecTime := parseRecencyTime(updatedAt, createdAt)
			docs = append(docs, cachedDocMeta{docID: string(docIDBuf), docType: string(docTypeBuf), scope: string(scopeBuf), botID: string(botIDBuf), projectID: string(projectIDBuf), kind: string(kindBuf), status: string(statusBuf), pin: pinInt != 0, createdAt: createdAt, updatedAt: updatedAt, recencyTime: recTime, hasRecencyTime: hasRecTime, tags: normTags, chunkStart: chunkIdx, chunkEnd: chunkIdx + 1})
		} else {
			docs[len(docs)-1].chunkEnd = chunkIdx + 1
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &vecCacheSnapshot{model: model, docs: docs, chunks: chunks, hasPending: s.hasPendingEmbeddings(ctx, model)}, nil
}

type pendingEmbedChunk struct {
	chunkID, sha256, text string
}

func (s *Store) SyncEmbeddings(ctx context.Context) (int, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	s.embedMu.Lock()
	defer s.embedMu.Unlock()
	s.embedInFlight.Store(true)
	defer s.embedInFlight.Store(false)
	initCfg, embedClient := s.runtimeConfig()
	if !initCfg.Semantic.Enabled || embedClient == nil || !embedClient.Ready() || s.db == nil {
		return 0, nil
	}
	model := embedClient.Model()
	pending, err := s.snapshotPendingEmbeddings(ctx, model)
	if err != nil || len(pending) == 0 {
		return 0, err
	}
	isStillCurrent := func() bool {
		liveCfg, liveClient := s.runtimeConfig()
		return liveCfg.Semantic.Enabled && liveClient == embedClient && liveClient.Ready() && liveClient.Model() == model
	}
	embedded := 0
	// Pull precomputed vectors from online Mesh peers first so multiple devices
	// share the vector index without duplicating local compute or API billing.
	reused, pending := s.pullMeshMemoryVectors(ctx, embedClient, model, pending)
	embedded += reused
	if len(pending) == 0 {
		return embedded, nil
	}
	var lastErr error
	for start := 0; start < len(pending); start += embeddingBatchSize {
		if err := ctx.Err(); err != nil {
			return embedded, err
		}
		if !isStillCurrent() {
			return embedded, nil
		}
		end := start + embeddingBatchSize
		zzIf(end > len(pending), func() { end = len(pending) })
		batch := pending[start:end]
		inputs := make([]string, len(batch))
		for i, p := range batch {
			inputs[i] = truncateEmbedInput(p.text, embedClient.maxInputRunes)
		}
		vecs, batchErr := embedClient.Embed(ctx, inputs)
		if batchErr != nil {
			if ctx.Err() != nil {
				return embedded, ctx.Err()
			}
			if !isStillCurrent() {
				return embedded, nil
			}
			if len(batch) == 1 {
				return embedded, batchErr
			}
			vecs = make([][]float32, len(batch))
			succeeded := 0
			var singleErr error
			for i := range batch {
				if ctx.Err() != nil {
					return embedded, ctx.Err()
				}
				if !isStillCurrent() {
					return embedded, nil
				}
				single, sErr := embedClient.Embed(ctx, []string{inputs[i]})
				if sErr != nil {
					if ctx.Err() != nil {
						return embedded, ctx.Err()
					}
					if !isStillCurrent() {
						return embedded, nil
					}
					singleErr = sErr
					continue
				}
				if len(single) > 0 && len(single[0]) > 0 {
					vecs[i] = single[0]
					succeeded++
				}
			}
			if succeeded == 0 {
				if singleErr != nil {
					return embedded, singleErr
				}
				return embedded, batchErr
			}
			zzIf(singleErr != nil, func() { lastErr = singleErr })
		}
		written, commitErr := s.commitEmbeddingBatch(ctx, embedClient, model, batch, vecs)
		embedded += written
		if commitErr != nil {
			return embedded, commitErr
		}
		if !isStillCurrent() {
			return embedded, nil
		}
	}
	return embedded, lastErr
}
func (s *Store) snapshotPendingEmbeddings(ctx context.Context, model string) ([]pendingEmbedChunk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, nil
	}
	rows, err := s.db.QueryContext(
		ctx,
		`
		SELECT c.chunk_id, c.sha256, d.title, c.heading, c.text
		FROM memory_chunks c
		JOIN memory_docs d ON d.doc_id = c.doc_id
		LEFT JOIN memory_embeddings e ON e.chunk_id = c.chunk_id AND e.model = ?
		WHERE e.chunk_id IS NULL AND c.text != ''
		ORDER BY c.chunk_id ASC
	`,
		model,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pending []pendingEmbedChunk
	for rows.Next() {
		var cid, sha, title, heading, text string
		if scanErr := rows.Scan(&cid, &sha, &title, &heading, &text); scanErr != nil {
			return nil, scanErr
		}
		combined := strings.TrimSpace(title + "\n" + heading + "\n" + text)
		pending = append(pending, pendingEmbedChunk{chunkID: cid, sha256: sha, text: combined})
	}
	return pending, rows.Err()
}
func (s *Store) commitEmbeddingBatch(ctx context.Context, expectedClient *EmbeddingClient, model string, batch []pendingEmbedChunk, vecs [][]float32) (int, error) {
	if len(batch) == 0 || len(vecs) == 0 {
		return 0, nil
	}
	if cfg, curClient := s.runtimeConfig(); !cfg.Semantic.Enabled || curClient == nil || curClient != expectedClient || curClient.Model() != model {
		return 0, nil
	}
	nowISO := s.now().UTC().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO memory_embeddings(chunk_id, model, dim, vec, updated_at)
		SELECT ?, ?, ?, ?, ?
		WHERE EXISTS (SELECT 1 FROM memory_chunks WHERE chunk_id = ? AND sha256 = ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	written := 0
	var encBuf []byte
	for i, vec := range vecs {
		if i >= len(batch) || len(vec) == 0 {
			continue
		}
		encBuf = encodeFloat32sInto(vec, encBuf)
		res, execErr := stmt.ExecContext(ctx, batch[i].chunkID, model, len(vec), encBuf, nowISO, batch[i].chunkID, batch[i].sha256)
		if execErr != nil {
			return 0, execErr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			written++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	zzIf(written > 0, func() { s.invalidateEmbeddingCache() })
	return written, nil
}
func (s *Store) hasPendingEmbeddings(ctx context.Context, model string) bool {
	if s == nil || s.readerDB() == nil || strings.TrimSpace(model) == "" {
		return false
	}
	var one int
	err := s.readerDB().QueryRowContext(
		ctx,
		`
		SELECT 1
		FROM memory_chunks c
		LEFT JOIN memory_embeddings e ON e.chunk_id = c.chunk_id AND e.model = ?
		WHERE e.chunk_id IS NULL AND c.text != ''
		LIMIT 1
	`,
		model,
	).Scan(&one)
	return err == nil
}
func (s *Store) triggerEmbedBackfill() {
	if s == nil || s.db == nil || s.embedInFlight.Load() {
		return
	}
	s.bgMu.Lock()
	if s.closed || s.bgEmbedActive {
		s.bgMu.Unlock()
		return
	}
	zzIf(s.bgCtx == nil, func() { s.bgCtx, s.bgCancel = context.WithCancel(context.Background()) })
	ctx := s.bgCtx
	s.bgEmbedActive = true
	s.bgWG.Add(1)
	s.bgMu.Unlock()
	go func() {
		defer s.bgWG.Done()
		defer func() {
			s.bgMu.Lock()
			s.bgEmbedActive = false
			s.bgMu.Unlock()
		}()
		if _, err := s.SyncEmbeddings(ctx); err != nil {
			if !errors.Is(err, context.Canceled) {
				log.Printf("[memory] background embedding backfill failed: %v", err)
				s.backfillErrMu.Lock()
				s.lastBackfillErr = err.Error()
				s.lastBackfillErrAt = time.Now().UTC()
				s.backfillErrMu.Unlock()
			}
			return
		}
		s.backfillErrMu.Lock()
		s.lastBackfillErr = ""
		s.lastBackfillErrAt = time.Time{}
		s.backfillErrMu.Unlock()
	}()
}
func (s *Store) LastEmbedBackfillError() (string, time.Time) {
	if s == nil {
		return "", time.Time{}
	}
	s.backfillErrMu.RLock()
	defer s.backfillErrMu.RUnlock()
	return s.lastBackfillErr, s.lastBackfillErrAt
}
func (s *Store) semanticStatus(ctx context.Context) *SemanticStatus {
	cfg, embedClient := s.runtimeConfig()
	provider, modelName := normalizeEmbedProvider(cfg.Semantic.Provider), strings.TrimSpace(cfg.Semantic.Model)
	if provider == EmbedProviderLocal {
		if p, ok := FindLocalEmbedPreset(cfg.Semantic.LocalModel); ok {
			modelName = p.ID
		} else {
			modelName = strings.TrimSpace(cfg.Semantic.LocalModel)
		}
	}
	st := &SemanticStatus{
		Enabled:             cfg.Semantic.Enabled,
		Provider:            provider,
		Model:               modelName,
		PreferredHost:       strings.TrimSpace(cfg.Semantic.PreferredHost),
		OwnerHostID:         strings.TrimSpace(cfg.Semantic.OwnerHostID),
		SharedVectorsReused: s.sharedVectorsReused.Load(),
	}
	zzIf(embedClient != nil && embedClient.Ready(), func() { st.ModelReady = true })
	if s.localLlama != nil {
		activeLocal := zzPick(cfg.Semantic.Enabled && provider == EmbedProviderLocal, modelName, "")
		ls := s.localLlama.Status(activeLocal)
		st.Local = &ls
	}
	if snap, err := s.getOrLoadMetaCache(ctx); err == nil && snap != nil {
		if st.TotalChunks = snap.totalChunks; st.Model != "" {
			st.EmbeddedChunks = snap.embeddedByMod[st.Model]
		} else {
			st.EmbeddedChunks = snap.embeddedTotal
		}
		st.IndexReady = st.EmbeddedChunks > 0
	}
	if st.Error == "" {
		if lastErr, _ := s.LastEmbedBackfillError(); lastErr != "" {
			st.Error = lastErr
		}
	}
	st.Active = st.Enabled && st.ModelReady && (st.IndexReady || st.TotalChunks == 0)
	return st
}
func normalizeEmbedProvider(p string) string {
	return zzPick(strings.EqualFold(strings.TrimSpace(p), EmbedProviderLocal), EmbedProviderLocal, EmbedProviderCustom)
}
