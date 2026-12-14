package memory

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultEmbeddingTimeout   = 15 * time.Second
	localEmbeddingTimeout     = 60 * time.Second
	embeddingBatchSize        = 32
	queryCacheMaxEntries      = 64
	queryCacheTTL             = 5 * time.Minute
	defaultEmbedMaxInputRunes = 4000
)

type cachedQueryVec struct {
	vec       []float32
	expiresAt time.Time
}

type EmbeddingClient struct {
	cfg           EmbeddingConfig
	endpoint      string
	endpointLease func(ctx context.Context) (string, func(), error)
	customEmbed   func(ctx context.Context, model string, inputs []string) ([][]float32, error)
	readyFn       func() bool
	httpClient    *http.Client
	maxInputRunes int

	cacheMu sync.Mutex
	cache   map[string]cachedQueryVec
}

func NewEmbeddingClient(cfg EmbeddingConfig) *EmbeddingClient {
	timeout := defaultEmbeddingTimeout
	if cfg.TimeoutSec > 0 {
		timeout = time.Duration(cfg.TimeoutSec) * time.Second
	}
	return &EmbeddingClient{
		cfg:           cfg,
		endpoint:      normalizeEmbeddingEndpoint(cfg.BaseURL),
		httpClient:    &http.Client{Timeout: timeout},
		maxInputRunes: defaultEmbedMaxInputRunes,
		cache:         make(map[string]cachedQueryVec),
	}
}

func NewLocalEmbeddingClient(mgr *LocalLlamaManager, cfg EmbeddingConfig) *EmbeddingClient {
	preset, ok := FindLocalEmbedPreset(cfg.LocalModel)
	modelID := strings.TrimSpace(cfg.LocalModel)
	maxRunes := defaultEmbedMaxInputRunes
	if ok {
		modelID = preset.ID
		if preset.ContextLen > 0 {
			maxRunes = (preset.ContextLen * 3) / 5
			if maxRunes < 512 {
				maxRunes = 512
			}
		}
	}
	cfg.Provider = EmbedProviderLocal
	cfg.LocalModel = modelID
	cfg.Model = modelID
	cfg.APIKey = ""
	timeout := localEmbeddingTimeout
	if cfg.TimeoutSec > 0 {
		timeout = time.Duration(cfg.TimeoutSec) * time.Second
	}
	return &EmbeddingClient{
		cfg:           cfg,
		httpClient:    &http.Client{Timeout: timeout},
		maxInputRunes: maxRunes,
		cache:         make(map[string]cachedQueryVec),
		readyFn: func() bool {
			return cfg.Enabled && ok && mgr != nil && mgr.IsModelInstalled(modelID)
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

func NewRoutedEmbeddingClient(
	cfg EmbeddingConfig,
	readyFn func() bool,
	embedFn func(ctx context.Context, model string, inputs []string) ([][]float32, error),
) *EmbeddingClient {
	modelID := strings.TrimSpace(cfg.Model)
	if modelID == "" {
		modelID = strings.TrimSpace(cfg.LocalModel)
	}
	maxRunes := defaultEmbedMaxInputRunes
	if preset, ok := FindLocalEmbedPreset(modelID); ok {
		modelID = preset.ID
		if preset.ContextLen > 0 {
			maxRunes = (preset.ContextLen * 3) / 5
			if maxRunes < 512 {
				maxRunes = 512
			}
		}
	}
	cfg.Model = modelID
	cfg.LocalModel = modelID
	return &EmbeddingClient{
		cfg:           cfg,
		customEmbed:   embedFn,
		readyFn:       readyFn,
		maxInputRunes: maxRunes,
		cache:         make(map[string]cachedQueryVec),
	}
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
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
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
			if len([]rune(in)) > c.maxInputRunes {
				if &reqInputs[0] == &inputs[0] {
					reqInputs = append([]string(nil), inputs...)
				}
				reqInputs[i] = truncateEmbedInput(in, c.maxInputRunes)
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
		endpoint, release, err = c.endpointLease(ctx)
		if err != nil {
			return nil, err
		}
		if release != nil {
			defer release()
		}
	}

	payload := map[string]any{
		"model": c.Model(),
		"input": reqInputs,
	}
	if c.cfg.Dimensions > 0 {
		payload["dimensions"] = c.cfg.Dimensions
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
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

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("embedding endpoint returned HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(parsed.Data) != len(inputs) {
		return nil, fmt.Errorf("embedding count mismatch: got %d, want %d", len(parsed.Data), len(inputs))
	}

	sort.SliceStable(parsed.Data, func(i, j int) bool { return parsed.Data[i].Index < parsed.Data[j].Index })
	out := make([][]float32, len(parsed.Data))
	for i, d := range parsed.Data {
		out[i] = d.Embedding
	}
	return out, nil
}

func (c *EmbeddingClient) EmbedQuery(ctx context.Context, query string) ([]float32, error) {
	key := c.Model() + "|" + strings.TrimSpace(query)
	now := time.Now()

	c.cacheMu.Lock()
	if hit, ok := c.cache[key]; ok && now.Before(hit.expiresAt) {
		c.cacheMu.Unlock()
		return hit.vec, nil
	}
	c.cacheMu.Unlock()

	vecs, err := c.Embed(ctx, []string{query})
	if err != nil {
		return nil, err
	}
	if len(vecs) == 0 {
		return nil, fmt.Errorf("empty embedding response")
	}

	c.cacheMu.Lock()
	if len(c.cache) >= queryCacheMaxEntries {
		for k, v := range c.cache {
			if now.After(v.expiresAt) {
				delete(c.cache, k)
			}
		}
		if len(c.cache) >= queryCacheMaxEntries {
			c.cache = make(map[string]cachedQueryVec)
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
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf
}

func DecodeFloat32s(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	n := len(b) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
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
	var d0, d1, d2, d3 float64
	var a0, a1, a2, a3 float64
	var b0, b1, b2, b3 float64
	i := 0
	for ; i+3 < n; i += 4 {
		fa0, fb0 := float64(a[i]), float64(b[i])
		fa1, fb1 := float64(a[i+1]), float64(b[i+1])
		fa2, fb2 := float64(a[i+2]), float64(b[i+2])
		fa3, fb3 := float64(a[i+3]), float64(b[i+3])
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
	dot := (d0 + d1) + (d2 + d3)
	normA := (a0 + a1) + (a2 + a3)
	normB := (b0 + b1) + (b2 + b3)
	for ; i < n; i++ {
		fa := float64(a[i])
		fb := float64(b[i])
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
	docID      string
	docType    string
	scope      string
	botID      string
	projectID  string
	kind       string
	status     string
	pin        bool
	createdAt  string
	updatedAt  string
	tags       []string
	chunkStart int
	chunkEnd   int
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
	docType   string
	scope     string
	botID     string
	projectID string
	status    string
	count     int
}

type metaCacheSnapshot struct {
	buckets       []countBucket
	totalChunks   int
	embeddedTotal int
	embeddedByMod map[string]int
}

func (s *Store) invalidateVecCache() {
	if s == nil {
		return
	}
	s.vecCacheMu.Lock()
	s.vecCacheGen++
	s.vecCache = nil
	s.metaCache = nil
	s.sessionVecGen++
	s.sessionVecCache = nil
	s.searchCache = nil
	s.searchCacheOverflow = false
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
	gen := s.vecCacheGen
	s.vecCacheMu.RUnlock()

	snap, err := s.loadMetaCacheFromDB(ctx)
	if err != nil {
		return nil, err
	}

	s.vecCacheMu.Lock()
	if s.vecCacheGen == gen {
		s.metaCache = snap
	}
	s.vecCacheMu.Unlock()
	return snap, nil
}

func (s *Store) loadMetaCacheFromDB(ctx context.Context) (*metaCacheSnapshot, error) {
	rdb := s.readerDB()
	if rdb == nil {
		return nil, nil
	}
	rows, err := rdb.QueryContext(ctx, `
		SELECT doc_type, scope, bot_id, project_id, status, COUNT(*)
		FROM memory_docs
		GROUP BY doc_type, scope, bot_id, project_id, status
	`)
	if err != nil {
		return nil, err
	}
	var buckets []countBucket
	for rows.Next() {
		var b countBucket
		if rows.Scan(&b.docType, &b.scope, &b.botID, &b.projectID, &b.status, &b.count) == nil {
			buckets = append(buckets, b)
		}
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}

	totalChunks := fmtDocCountQuery(rdb, ctx, "memory_chunks")
	embeddedByMod := make(map[string]int)
	embeddedTotal := 0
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

	return &metaCacheSnapshot{
		buckets:       buckets,
		totalChunks:   totalChunks,
		embeddedTotal: embeddedTotal,
		embeddedByMod: embeddedByMod,
	}, nil
}

func (s *Store) getOrLoadVecCache(ctx context.Context, model string) (*vecCacheSnapshot, error) {
	model = strings.TrimSpace(model)
	if s == nil || s.readerDB() == nil || model == "" {
		return nil, nil
	}
	s.vecCacheMu.RLock()
	if s.vecCache != nil && s.vecCache.model == model {
		snap := s.vecCache
		s.vecCacheMu.RUnlock()
		return snap, nil
	}
	gen := s.vecCacheGen
	s.vecCacheMu.RUnlock()

	snap, err := s.loadVecCacheFromDB(ctx, model)
	if err != nil {
		return nil, err
	}

	s.vecCacheMu.Lock()
	if s.vecCacheGen == gen {
		s.vecCache = snap
	}
	s.vecCacheMu.Unlock()
	return snap, nil
}

func (s *Store) loadVecCacheFromDB(ctx context.Context, model string) (*vecCacheSnapshot, error) {
	rdb := s.readerDB()
	if rdb == nil {
		return nil, nil
	}
	rows, err := rdb.QueryContext(ctx, `
		SELECT c.doc_id, d.doc_type, d.scope, d.bot_id, d.project_id, d.kind, d.status, d.pin,
		       d.created_at, d.updated_at, d.tags_json, e.chunk_id, e.vec
		FROM memory_embeddings e
		JOIN memory_chunks c ON c.chunk_id = e.chunk_id
		JOIN memory_docs d ON d.doc_id = c.doc_id
		WHERE e.model = ?
		ORDER BY c.doc_id ASC, c.chunk_index ASC
	`, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var (
		docs   []cachedDocMeta
		chunks []cachedChunkVec
	)
	for rows.Next() {
		var (
			docID, docType, scope, botID, projectID, kind, status string
			pinInt                                                int
			createdAt, updatedAt, tagsJSON                        string
			chunkID                                               string
			vecBlob                                               []byte
		)
		if err := rows.Scan(
			&docID, &docType, &scope, &botID, &projectID, &kind, &status, &pinInt,
			&createdAt, &updatedAt, &tagsJSON, &chunkID, &vecBlob,
		); err != nil {
			continue
		}
		vec := DecodeFloat32s(vecBlob)
		if len(vec) == 0 {
			continue
		}
		chunkIdx := len(chunks)
		chunks = append(chunks, cachedChunkVec{
			chunkID: chunkID,
			vec:     vec,
			norm:    vecNorm(vec),
		})
		if len(docs) == 0 || docs[len(docs)-1].docID != docID {
			var normTags []string
			if rawTags := decodeTagsJSON(tagsJSON); len(rawTags) > 0 {
				normTags = make([]string, 0, len(rawTags))
				for _, t := range rawTags {
					if nt := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#")); nt != "" {
						normTags = append(normTags, nt)
					}
				}
			}
			docs = append(docs, cachedDocMeta{
				docID:      docID,
				docType:    docType,
				scope:      scope,
				botID:      botID,
				projectID:  projectID,
				kind:       kind,
				status:     status,
				pin:        pinInt != 0,
				createdAt:  createdAt,
				updatedAt:  updatedAt,
				tags:       normTags,
				chunkStart: chunkIdx,
				chunkEnd:   chunkIdx + 1,
			})
		} else {
			docs[len(docs)-1].chunkEnd = chunkIdx + 1
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &vecCacheSnapshot{
		model:      model,
		docs:       docs,
		chunks:     chunks,
		hasPending: s.hasPendingEmbeddings(ctx, model),
	}, nil
}

type pendingEmbedChunk struct {
	chunkID string
	sha256  string
	text    string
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
	var lastErr error
	for start := 0; start < len(pending); start += embeddingBatchSize {
		if err := ctx.Err(); err != nil {
			return embedded, err
		}
		if !isStillCurrent() {
			return embedded, nil
		}
		end := start + embeddingBatchSize
		if end > len(pending) {
			end = len(pending)
		}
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
			if singleErr != nil {
				lastErr = singleErr
			}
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
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.chunk_id, c.sha256, d.title, c.heading, c.text
		FROM memory_chunks c
		JOIN memory_docs d ON d.doc_id = c.doc_id
		LEFT JOIN memory_embeddings e ON e.chunk_id = c.chunk_id AND e.model = ?
		WHERE e.chunk_id IS NULL AND c.text != ''
		ORDER BY c.chunk_id ASC
	`, model)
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
		combined := strings.TrimSpace(strings.Join([]string{title, heading, text}, "\n"))
		pending = append(pending, pendingEmbedChunk{chunkID: cid, sha256: sha, text: combined})
	}
	return pending, rows.Err()
}

func (s *Store) commitEmbeddingBatch(ctx context.Context, expectedClient *EmbeddingClient, model string, batch []pendingEmbedChunk, vecs [][]float32) (int, error) {
	if len(batch) == 0 || len(vecs) == 0 {
		return 0, nil
	}
	cfg, curClient := s.runtimeConfig()
	if !cfg.Semantic.Enabled || curClient == nil || curClient != expectedClient || curClient.Model() != model {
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

	written := 0
	for i, vec := range vecs {
		if i >= len(batch) || len(vec) == 0 {
			continue
		}
		res, execErr := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO memory_embeddings(chunk_id, model, dim, vec, updated_at)
			SELECT ?, ?, ?, ?, ?
			WHERE EXISTS (SELECT 1 FROM memory_chunks WHERE chunk_id = ? AND sha256 = ?)
		`, batch[i].chunkID, model, len(vec), EncodeFloat32s(vec), nowISO, batch[i].chunkID, batch[i].sha256)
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
	if written > 0 {
		s.invalidateVecCache()
	}
	return written, nil
}

func (s *Store) hasPendingEmbeddings(ctx context.Context, model string) bool {
	if s == nil || s.readerDB() == nil || strings.TrimSpace(model) == "" {
		return false
	}
	var one int
	err := s.readerDB().QueryRowContext(ctx, `
		SELECT 1
		FROM memory_chunks c
		LEFT JOIN memory_embeddings e ON e.chunk_id = c.chunk_id AND e.model = ?
		WHERE e.chunk_id IS NULL AND c.text != ''
		LIMIT 1
	`, model).Scan(&one)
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
	if s.bgCtx == nil {
		s.bgCtx, s.bgCancel = context.WithCancel(context.Background())
	}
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
		_, _ = s.SyncEmbeddings(ctx)
	}()
}

func (s *Store) semanticStatus(ctx context.Context) *SemanticStatus {
	cfg, embedClient := s.runtimeConfig()
	provider := normalizeEmbedProvider(cfg.Semantic.Provider)
	modelName := strings.TrimSpace(cfg.Semantic.Model)
	if provider == EmbedProviderLocal {
		if p, ok := FindLocalEmbedPreset(cfg.Semantic.LocalModel); ok {
			modelName = p.ID
		} else {
			modelName = strings.TrimSpace(cfg.Semantic.LocalModel)
		}
	}
	st := &SemanticStatus{
		Enabled:  cfg.Semantic.Enabled,
		Provider: provider,
		Model:    modelName,
	}
	if embedClient != nil && embedClient.Ready() {
		st.ModelReady = true
	}
	if s.localLlama != nil {
		activeLocal := ""
		if cfg.Semantic.Enabled && provider == EmbedProviderLocal {
			activeLocal = modelName
		}
		ls := s.localLlama.Status(activeLocal)
		st.Local = &ls
	}
	if snap, err := s.getOrLoadMetaCache(ctx); err == nil && snap != nil {
		st.TotalChunks = snap.totalChunks
		if st.Model != "" {
			st.EmbeddedChunks = snap.embeddedByMod[st.Model]
		} else {
			st.EmbeddedChunks = snap.embeddedTotal
		}
		st.IndexReady = st.EmbeddedChunks > 0
	}
	st.Active = st.Enabled && st.ModelReady && (st.IndexReady || st.TotalChunks == 0)
	return st
}

func normalizeEmbedProvider(p string) string {
	if strings.EqualFold(strings.TrimSpace(p), EmbedProviderLocal) {
		return EmbedProviderLocal
	}
	return EmbedProviderCustom
}
