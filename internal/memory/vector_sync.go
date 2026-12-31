package memory

import (
	"context"
	"database/sql"
	"encoding/base64"
	"strings"
)

const maxVectorLookupBatch = 64

// SessionVectorLookupKey identifies a session turn vector by stable message UID
// and normalized content hash so peers never reuse stale vectors.
type SessionVectorLookupKey struct {
	MsgUID      string `json:"msgUid"`
	ContentHash string `json:"contentHash"`
}

// MemoryVectorLookupRecord is a content-addressed memory chunk embedding exchanged
// across Mesh peers to avoid redundant computation and duplicate API billing.
type MemoryVectorLookupRecord struct {
	SHA256    string `json:"sha256"`
	Dim       int    `json:"dim"`
	VecB64    string `json:"vecB64"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// SessionVectorLookupRecord is a content-addressed session turn embedding exchanged
// across Mesh peers.
type SessionVectorLookupRecord struct {
	MsgUID      string `json:"msgUid"`
	ContentHash string `json:"contentHash"`
	Dim         int    `json:"dim"`
	VecB64      string `json:"vecB64"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

// MeshVectorCache allows a memory.Store to pull already-computed vectors from
// online Mesh peers before invoking local or paid embedding models.
type MeshVectorCache interface {
	LookupMemoryVectors(ctx context.Context, model string, chunkHashes []string) (map[string][]float32, error)
	LookupSessionVectors(ctx context.Context, model string, keys []SessionVectorLookupKey) (map[string][]float32, error)
}

func (s *Store) SetMeshVectorCache(cache MeshVectorCache) {
	if s == nil {
		return
	}
	s.cfgMu.Lock()
	s.meshVectorCache = cache
	s.cfgMu.Unlock()
}

func (s *Store) meshVectorCacheRef() MeshVectorCache {
	if s == nil {
		return nil
	}
	s.cfgMu.RLock()
	c := s.meshVectorCache
	s.cfgMu.RUnlock()
	return c
}

func (s *Store) SharedVectorsReused() int64 {
	if s == nil {
		return 0
	}
	return s.sharedVectorsReused.Load()
}

// LookupLocalMemoryVectorsByHash serves precomputed memory chunk vectors from
// this host's SQLite index for a peer vector cache lookup request.
func (s *Store) LookupLocalMemoryVectorsByHash(ctx context.Context, model string, hashes []string) ([]MemoryVectorLookupRecord, error) {
	model = strings.TrimSpace(model)
	if s == nil || s.readerDB() == nil || model == "" || len(hashes) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(hashes))
	unique := make([]string, 0, min(len(hashes), maxVectorLookupBatch))
	for _, h := range hashes {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		unique = append(unique, h)
		if len(unique) >= maxVectorLookupBatch {
			break
		}
	}
	if len(unique) == 0 {
		return nil, nil
	}
	ph := make([]string, len(unique))
	args := make([]any, 0, len(unique)+1)
	args = append(args, model)
	for i, h := range unique {
		ph[i] = "?"
		args = append(args, h)
	}
	rows, err := s.readerDB().QueryContext(ctx, `
		SELECT c.sha256, e.dim, e.vec, e.updated_at
		FROM memory_embeddings e
		JOIN memory_chunks c ON c.chunk_id = e.chunk_id
		WHERE e.model = ? AND c.sha256 IN (`+strings.Join(ph, ",")+`)
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	emitted := make(map[string]struct{}, len(unique))
	out := make([]MemoryVectorLookupRecord, 0, len(unique))
	var rawVec sql.RawBytes
	for rows.Next() {
		var sha, updatedAt string
		var dim int
		if rows.Scan(&sha, &dim, &rawVec, &updatedAt) != nil {
			continue
		}
		if sha == "" || len(rawVec) == 0 || len(rawVec)%4 != 0 {
			continue
		}
		if _, dup := emitted[sha]; dup {
			continue
		}
		emitted[sha] = struct{}{}
		if dim <= 0 {
			dim = len(rawVec) / 4
		}
		out = append(out, MemoryVectorLookupRecord{
			SHA256:    sha,
			Dim:       dim,
			VecB64:    base64.StdEncoding.EncodeToString(rawVec),
			UpdatedAt: updatedAt,
		})
	}
	return out, rows.Err()
}

// LookupLocalSessionVectors serves precomputed session turn vectors from this
// host's SQLite index matching both msg_uid and content_hash.
func (s *Store) LookupLocalSessionVectors(ctx context.Context, model string, keys []SessionVectorLookupKey) ([]SessionVectorLookupRecord, error) {
	model = strings.TrimSpace(model)
	if s == nil || s.readerDB() == nil || model == "" || len(keys) == 0 {
		return nil, nil
	}
	wantHash := make(map[string]string, len(keys))
	uids := make([]string, 0, min(len(keys), maxVectorLookupBatch))
	for _, k := range keys {
		uid := strings.TrimSpace(k.MsgUID)
		hash := strings.TrimSpace(k.ContentHash)
		if uid == "" || hash == "" {
			continue
		}
		if _, dup := wantHash[uid]; dup {
			continue
		}
		wantHash[uid] = hash
		uids = append(uids, uid)
		if len(uids) >= maxVectorLookupBatch {
			break
		}
	}
	if len(uids) == 0 {
		return nil, nil
	}
	ph := make([]string, len(uids))
	args := make([]any, 0, len(uids)+1)
	args = append(args, model)
	for i, uid := range uids {
		ph[i] = "?"
		args = append(args, uid)
	}
	rows, err := s.readerDB().QueryContext(ctx, `
		SELECT msg_uid, content_hash, dims, vector, updated_at
		FROM session_turn_embeddings
		WHERE model = ? AND msg_uid IN (`+strings.Join(ph, ",")+`)
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SessionVectorLookupRecord, 0, len(uids))
	var rawVec sql.RawBytes
	for rows.Next() {
		var uid, hash, updatedAt string
		var dim int
		if rows.Scan(&uid, &hash, &dim, &rawVec, &updatedAt) != nil {
			continue
		}
		if wantHash[uid] != hash || len(rawVec) == 0 || len(rawVec)%4 != 0 {
			continue
		}
		if dim <= 0 {
			dim = len(rawVec) / 4
		}
		out = append(out, SessionVectorLookupRecord{
			MsgUID:      uid,
			ContentHash: hash,
			Dim:         dim,
			VecB64:      base64.StdEncoding.EncodeToString(rawVec),
			UpdatedAt:   updatedAt,
		})
	}
	return out, rows.Err()
}

// DecodeVectorBase64 decodes a base64-encoded little-endian float32 vector.
func DecodeVectorBase64(b64 string) []float32 {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) == 0 || len(raw)%4 != 0 {
		return nil
	}
	return DecodeFloat32s(raw)
}

func (s *Store) pullMeshMemoryVectors(ctx context.Context, embedClient *EmbeddingClient, model string, pending []pendingEmbedChunk) (int, []pendingEmbedChunk) {
	cache := s.meshVectorCacheRef()
	if cache == nil || len(pending) == 0 || strings.TrimSpace(model) == "" {
		return 0, pending
	}
	reused := 0
	remaining := make([]pendingEmbedChunk, 0, len(pending))
	for start := 0; start < len(pending); start += maxVectorLookupBatch {
		if ctx.Err() != nil {
			remaining = append(remaining, pending[start:]...)
			break
		}
		end := min(start+maxVectorLookupBatch, len(pending))
		batch := pending[start:end]
		hashes := make([]string, 0, len(batch))
		seen := make(map[string]struct{}, len(batch))
		for _, item := range batch {
			if item.sha256 == "" {
				continue
			}
			if _, ok := seen[item.sha256]; ok {
				continue
			}
			seen[item.sha256] = struct{}{}
			hashes = append(hashes, item.sha256)
		}
		hits, err := cache.LookupMemoryVectors(ctx, model, hashes)
		if err != nil || len(hits) == 0 {
			remaining = append(remaining, batch...)
			continue
		}
		hitBatch := make([]pendingEmbedChunk, 0, len(batch))
		hitVecs := make([][]float32, 0, len(batch))
		for _, item := range batch {
			if vec := hits[item.sha256]; len(vec) > 0 {
				hitBatch = append(hitBatch, item)
				hitVecs = append(hitVecs, vec)
			} else {
				remaining = append(remaining, item)
			}
		}
		if len(hitBatch) > 0 {
			written, commitErr := s.commitEmbeddingBatch(ctx, embedClient, model, hitBatch, hitVecs)
			if commitErr == nil && written > 0 {
				reused += written
				s.sharedVectorsReused.Add(int64(written))
			} else if commitErr != nil {
				remaining = append(remaining, hitBatch...)
			}
		}
	}
	return reused, remaining
}
