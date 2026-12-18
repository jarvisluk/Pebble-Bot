package syncer

import (
	"sync"
	"time"
)

const (
	// dirMTimeCacheSafeAge ensures we only cache directory listings whose mtime
	// is strictly older than now - 2s, avoiding POSIX/APFS/ext4 timestamp
	// granularity races when files are created/deleted/renamed in the same second.
	dirMTimeCacheSafeAge = 2 * time.Second

	manifestDirCacheShards       = 16
	manifestDirCacheMaxPerShard  = 512 // 8,192 total cached directories
)

type cachedSubdirEntry struct {
	name string
	rel  string
	abs  string
}

type cachedFileEntry struct {
	rel string
	abs string
}

// cachedDirListing holds the pre-filtered directory listing (subdirectories,
// syncable file candidates, and skipped symlinks) for a directory whose mtime
// matched mtimeNano.
//
// IMPORTANT: Modifying an existing file's content does NOT change its parent
// directory's mtime on POSIX/APFS. Callers MUST still Lstat every file in
// `files` (and recurse into `subdirs`) so in-place file edits are always
// detected immediately. This cache eliminates open/ReadDir/close syscalls,
// DirEntry allocations, and filename/path exclusion checks on unchanged dirs.
type cachedDirListing struct {
	mtimeNano   int64
	subdirs     []cachedSubdirEntry
	files       []cachedFileEntry
	symlinkRels []string
}

type dirCacheShard struct {
	mu      sync.RWMutex
	entries map[string]*cachedDirListing
}

type manifestDirCache struct {
	shards [manifestDirCacheShards]dirCacheShard
}

var defaultManifestDirCache = newManifestDirCache()

func newManifestDirCache() *manifestDirCache {
	return &manifestDirCache{}
}

func (c *manifestDirCache) shardFor(absDir string) *dirCacheShard {
	// FNV-1a 32-bit hash over absDir for even shard distribution.
	var h uint32 = 2166136261
	for i := 0; i < len(absDir); i++ {
		h ^= uint32(absDir[i])
		h *= 16777619
	}
	return &c.shards[h&(manifestDirCacheShards-1)]
}

// Lookup returns a cached directory listing when absDir's current mtimeNano
// matches the cached value and is strictly older than safeCutoffNano.
func (c *manifestDirCache) Lookup(absDir string, mtimeNano, safeCutoffNano int64) (*cachedDirListing, bool) {
	if c == nil || mtimeNano == 0 || mtimeNano >= safeCutoffNano {
		return nil, false
	}
	sh := c.shardFor(absDir)
	sh.mu.RLock()
	ent := sh.entries[absDir]
	sh.mu.RUnlock()
	if ent != nil && ent.mtimeNano == mtimeNano {
		return ent, true
	}
	return nil, false
}

// Store caches listing for absDir if its mtimeNano is strictly older than
// safeCutoffNano.
func (c *manifestDirCache) Store(absDir string, listing *cachedDirListing, safeCutoffNano int64) {
	if c == nil || listing == nil || listing.mtimeNano == 0 || listing.mtimeNano >= safeCutoffNano {
		return
	}
	sh := c.shardFor(absDir)
	sh.mu.Lock()
	if sh.entries == nil || len(sh.entries) >= manifestDirCacheMaxPerShard {
		sh.entries = make(map[string]*cachedDirListing, 64)
	}
	sh.entries[absDir] = listing
	sh.mu.Unlock()
}

// Evict removes a single directory from the cache (e.g., if a cached file
// disappeared unexpectedly during Lstat).
func (c *manifestDirCache) Evict(absDir string) {
	if c == nil {
		return
	}
	sh := c.shardFor(absDir)
	sh.mu.Lock()
	delete(sh.entries, absDir)
	sh.mu.Unlock()
}

// Clear drops all cached directory listings.
func (c *manifestDirCache) Clear() {
	if c == nil {
		return
	}
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		sh.entries = nil
		sh.mu.Unlock()
	}
}
