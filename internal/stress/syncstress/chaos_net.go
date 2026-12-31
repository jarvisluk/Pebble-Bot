package syncstress

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// ErrChaosPartitioned is returned when a link is cut by an active network partition.
	ErrChaosPartitioned = errors.New("chaos: network partition active")
	// ErrChaosDropped is returned when a request or frame is dropped by fault injection.
	ErrChaosDropped = errors.New("chaos: packet dropped")
	// ErrChaosStreamAborted is returned when a stream suffers an injected mid-flight crash/reset.
	ErrChaosStreamAborted = errors.New("chaos: stream aborted mid-flight")
)

type linkKey struct {
	src string
	dst string
}

// ChaosController coordinates deterministic network partitions, latency/jitter,
// packet drops, reordering, hard-kill switches, and wire telemetry across a cluster.
type ChaosController struct {
	mu           sync.RWMutex
	cfg          ChaosConfig
	rng          *rand.Rand
	isolated     map[string]bool
	partitioned  map[linkKey]bool
	urlToNode    map[string]string
	dropOverride *float64

	requestsTotal     atomic.Int64
	requestsDropped   atomic.Int64
	requestsPartition atomic.Int64
	requestsReordered atomic.Int64
	cache304Hits      atomic.Int64
	streamAborts      atomic.Int64
	hardKills         atomic.Int64
	bytesSent         atomic.Int64
	bytesReceived     atomic.Int64
}

// NewChaosController creates a seeded controller.
func NewChaosController(cfg ChaosConfig) *ChaosController {
	seed := cfg.Seed
	if seed == 0 {
		seed = 1
	}
	u := uint64(seed)
	return &ChaosController{
		cfg:         cfg,
		rng:         rand.New(rand.NewPCG(u, u^0x9e3779b97f4a7c15)),
		isolated:    make(map[string]bool),
		partitioned: make(map[linkKey]bool),
		urlToNode:   make(map[string]string),
	}
}

// RegisterNodeURL maps a peer's base URL or host:port to its logical node ID.
func (c *ChaosController) RegisterNodeURL(rawURL, nodeID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		c.urlToNode[u.Host] = nodeID
	}
	c.urlToNode[strings.TrimRight(rawURL, "/")] = nodeID
}

// ResolveHost maps a host:port string to a registered node ID (or returns host unchanged).
func (c *ChaosController) ResolveHost(host string) string {
	if c == nil {
		return host
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if id, ok := c.urlToNode[host]; ok {
		return id
	}
	return host
}

// IsolateNode cuts all bidirectional traffic to/from nodeID.
func (c *ChaosController) IsolateNode(nodeID string) {
	c.mu.Lock()
	c.isolated[nodeID] = true
	c.mu.Unlock()
}

// HealNode restores traffic to/from nodeID.
func (c *ChaosController) HealNode(nodeID string) {
	c.mu.Lock()
	delete(c.isolated, nodeID)
	c.mu.Unlock()
}

// PartitionPair cuts bidirectional traffic between nodeA and nodeB.
func (c *ChaosController) PartitionPair(nodeA, nodeB string) {
	c.mu.Lock()
	c.partitioned[linkKey{src: nodeA, dst: nodeB}] = true
	c.partitioned[linkKey{src: nodeB, dst: nodeA}] = true
	c.mu.Unlock()
}

// HealAll removes all node isolations and pairwise partitions.
func (c *ChaosController) HealAll() {
	c.mu.Lock()
	clear(c.isolated)
	clear(c.partitioned)
	c.mu.Unlock()
}

// SetDropRate overrides the active drop rate (e.g., 0 during convergence verification).
func (c *ChaosController) SetDropRate(rate float64) {
	c.mu.Lock()
	v := rate
	c.dropOverride = &v
	c.mu.Unlock()
}

// ClearDropRateOverride restores the configured DropRate.
func (c *ChaosController) ClearDropRateOverride() {
	c.mu.Lock()
	c.dropOverride = nil
	c.mu.Unlock()
}

// RecordHardKill increments the hard-kill counter.
func (c *ChaosController) RecordHardKill() {
	if c != nil {
		c.hardKills.Add(1)
	}
}

// IsPartitioned returns true if traffic from src to dst is currently blocked.
func (c *ChaosController) IsPartitioned(src, dst string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.isolated[src] || c.isolated[dst] {
		return true
	}
	return c.partitioned[linkKey{src: src, dst: dst}]
}

func (c *ChaosController) randFloat() float64 {
	c.mu.Lock()
	v := c.rng.Float64()
	c.mu.Unlock()
	return v
}

func (c *ChaosController) shouldDrop() bool {
	c.mu.RLock()
	rate := c.cfg.DropRate
	if c.dropOverride != nil {
		rate = *c.dropOverride
	}
	c.mu.RUnlock()
	if rate <= 0 {
		return false
	}
	return c.randFloat() < rate
}

func (c *ChaosController) sampleDelay() (delay time.Duration, reordered bool) {
	c.mu.RLock()
	minD := c.cfg.LatencyMin
	maxD := c.cfg.LatencyMax
	reorderRate := c.cfg.ReorderRate
	c.mu.RUnlock()

	if maxD < minD {
		maxD = minD
	}
	if maxD > 0 {
		span := maxD - minD
		if span > 0 {
			delay = minD + time.Duration(c.randFloat()*float64(span))
		} else {
			delay = minD
		}
	}
	if reorderRate > 0 && c.randFloat() < reorderRate {
		// Add a short skew to reorder concurrent in-flight requests/frames.
		delay += 4*time.Millisecond + time.Duration(c.randFloat()*float64(12*time.Millisecond))
		reordered = true
	}
	return delay, reordered
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Stats returns a point-in-time snapshot of all chaos and byte-transfer counters.
func (c *ChaosController) Stats() ChaosStats {
	if c == nil {
		return ChaosStats{}
	}
	sent := c.bytesSent.Load()
	recv := c.bytesReceived.Load()
	return ChaosStats{
		RequestsTotal:      c.requestsTotal.Load(),
		RequestsDropped:    c.requestsDropped.Load(),
		RequestsPartition:  c.requestsPartition.Load(),
		RequestsReordered:  c.requestsReordered.Load(),
		Cache304Hits:       c.cache304Hits.Load(),
		StreamAborts:       c.streamAborts.Load(),
		HardKillsInjected:  c.hardKills.Load(),
		BytesSent:          sent,
		BytesReceived:      recv,
		TotalBytesTransfer: sent + recv,
	}
}

// SnapshotTransferBytes returns current total transferred bytes (sent + received).
func (c *ChaosController) SnapshotTransferBytes() int64 {
	if c == nil {
		return 0
	}
	return c.bytesSent.Load() + c.bytesReceived.Load()
}

// ChaosTransport wraps an http.RoundTripper with partition, latency, reorder,
// drop, and exact byte-accounting injection for a source node.
type ChaosTransport struct {
	SrcNodeID string
	Base      http.RoundTripper
	Chaos     *ChaosController
}

// NewClient returns an *http.Client using a ChaosTransport bound to srcNodeID.
func (c *ChaosController) NewClient(srcNodeID string, base http.RoundTripper, timeout time.Duration) *http.Client {
	if base == nil {
		base = &http.Transport{
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 32,
			IdleConnTimeout:     15 * time.Second,
		}
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &ChaosTransport{
			SrcNodeID: srcNodeID,
			Base:      base,
			Chaos:     c,
		},
	}
}

// RoundTrip implements http.RoundTripper.
func (t *ChaosTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	if t.Chaos == nil {
		return base.RoundTrip(req)
	}
	t.Chaos.requestsTotal.Add(1)
	dst := t.Chaos.ResolveHost(req.URL.Host)
	if t.Chaos.IsPartitioned(t.SrcNodeID, dst) {
		t.Chaos.requestsPartition.Add(1)
		return nil, fmt.Errorf("%w: %s -> %s", ErrChaosPartitioned, t.SrcNodeID, dst)
	}
	delay, reordered := t.Chaos.sampleDelay()
	if reordered {
		t.Chaos.requestsReordered.Add(1)
	}
	if err := sleepWithContext(req.Context(), delay); err != nil {
		return nil, err
	}
	if t.Chaos.IsPartitioned(t.SrcNodeID, dst) {
		t.Chaos.requestsPartition.Add(1)
		return nil, fmt.Errorf("%w: %s -> %s", ErrChaosPartitioned, t.SrcNodeID, dst)
	}
	if t.Chaos.shouldDrop() {
		t.Chaos.requestsDropped.Add(1)
		return nil, fmt.Errorf("%w: %s %s", ErrChaosDropped, req.Method, req.URL.Path)
	}

	reqCopy := req.Clone(req.Context())
	if reqCopy.Body != nil {
		reqCopy.Body = &countingReadCloser{
			rc:      reqCopy.Body,
			counter: &t.Chaos.bytesSent,
		}
	}
	resp, err := base.RoundTrip(reqCopy)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotModified {
		t.Chaos.cache304Hits.Add(1)
	}
	if resp.Body != nil {
		resp.Body = &countingReadCloser{
			rc:      resp.Body,
			counter: &t.Chaos.bytesReceived,
		}
	}
	return resp, nil
}

type countingReadCloser struct {
	rc      io.ReadCloser
	counter *atomic.Int64
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.rc.Read(p)
	if n > 0 && c.counter != nil {
		c.counter.Add(int64(n))
	}
	return n, err
}

func (c *countingReadCloser) Close() error {
	return c.rc.Close()
}

// ChaosStream wraps an io.ReadWriteCloser (such as net.Pipe used for eventlog
// Negentropy reconciliation) with partition checks, latency/jitter, byte accounting,
// and optional mid-flight abort after a configured byte threshold.
type ChaosStream struct {
	rw             io.ReadWriteCloser
	src            string
	dst            string
	chaos          *ChaosController
	abortAfterByte int64
	written        atomic.Int64
	aborted        atomic.Bool
}

// NewChaosStream wraps rw between src and dst. If abortAfterBytes > 0, the stream
// closes abruptly once that many bytes are written, simulating sudden power loss or
// process hard-kill mid-reconciliation.
func NewChaosStream(rw io.ReadWriteCloser, src, dst string, chaos *ChaosController, abortAfterBytes int64) *ChaosStream {
	return &ChaosStream{
		rw:             rw,
		src:            src,
		dst:            dst,
		chaos:          chaos,
		abortAfterByte: abortAfterBytes,
	}
}

func (s *ChaosStream) Read(p []byte) (int, error) {
	if s.chaos != nil && s.chaos.IsPartitioned(s.src, s.dst) {
		s.chaos.requestsPartition.Add(1)
		_ = s.rw.Close()
		return 0, fmt.Errorf("%w: stream %s <- %s", ErrChaosPartitioned, s.src, s.dst)
	}
	n, err := s.rw.Read(p)
	if n > 0 && s.chaos != nil {
		s.chaos.bytesReceived.Add(int64(n))
	}
	return n, err
}

func (s *ChaosStream) Write(p []byte) (int, error) {
	if s.chaos != nil {
		if s.chaos.IsPartitioned(s.src, s.dst) {
			s.chaos.requestsPartition.Add(1)
			_ = s.rw.Close()
			return 0, fmt.Errorf("%w: stream %s -> %s", ErrChaosPartitioned, s.src, s.dst)
		}
		delay, reordered := s.chaos.sampleDelay()
		if reordered {
			s.chaos.requestsReordered.Add(1)
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			<-timer.C
		}
	}
	if s.abortAfterByte > 0 {
		prev := s.written.Load()
		if prev >= s.abortAfterByte {
			if s.aborted.CompareAndSwap(false, true) && s.chaos != nil {
				s.chaos.streamAborts.Add(1)
			}
			_ = s.rw.Close()
			return 0, ErrChaosStreamAborted
		}
		if prev+int64(len(p)) > s.abortAfterByte {
			allow := int(s.abortAfterByte - prev)
			if allow > 0 {
				n, _ := s.rw.Write(p[:allow])
				s.written.Add(int64(n))
				if s.chaos != nil {
					s.chaos.bytesSent.Add(int64(n))
				}
			}
			if s.aborted.CompareAndSwap(false, true) && s.chaos != nil {
				s.chaos.streamAborts.Add(1)
			}
			_ = s.rw.Close()
			return 0, ErrChaosStreamAborted
		}
	}
	n, err := s.rw.Write(p)
	if n > 0 {
		s.written.Add(int64(n))
		if s.chaos != nil {
			s.chaos.bytesSent.Add(int64(n))
		}
	}
	return n, err
}

func (s *ChaosStream) Close() error {
	return s.rw.Close()
}

// LegacyPeerMiddleware degrades HTTP sync responses to emulate a pre-upgrade
// heterogeneous peer: strips the newer `executable` manifest field and optionally
// drops ETag headers so new<->old multi-round convergence is tested realistically.
func LegacyPeerMiddleware(next http.Handler, stripExecutable, stripETag bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sync/manifest" {
			next.ServeHTTP(w, r)
			return
		}
		rec := &bufferedResponseWriter{header: make(http.Header)}
		next.ServeHTTP(rec, r)

		for k, vals := range rec.header {
			if stripETag && strings.EqualFold(k, "ETag") {
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		body := rec.buf.Bytes()
		if status == http.StatusOK && stripExecutable && len(body) > 0 {
			var doc map[string]any
			if err := json.Unmarshal(body, &doc); err == nil {
				if files, ok := doc["files"].([]any); ok {
					for _, raw := range files {
						if m, ok := raw.(map[string]any); ok {
							delete(m, "executable")
						}
					}
					if rewritten, err := json.Marshal(doc); err == nil {
						body = rewritten
						w.Header().Del("Content-Length")
					}
				}
			}
		}
		w.WriteHeader(status)
		if len(body) > 0 {
			_, _ = w.Write(body)
		}
	})
}

type bufferedResponseWriter struct {
	header http.Header
	buf    bytes.Buffer
	status int
}

func (b *bufferedResponseWriter) Header() http.Header         { return b.header }
func (b *bufferedResponseWriter) WriteHeader(statusCode int)  { b.status = statusCode }
func (b *bufferedResponseWriter) Write(p []byte) (int, error) { return b.buf.Write(p) }

// TopologyEdges returns directed (src, dst) pairs for one round of peer sync
// according to the requested cluster topology.
func TopologyEdges(nodeIDs []string, topo Topology) [][2]string {
	n := len(nodeIDs)
	if n < 2 {
		return nil
	}
	var edges [][2]string
	switch topo {
	case TopologyChain:
		for i := 0; i < n-1; i++ {
			edges = append(edges, [2]string{nodeIDs[i+1], nodeIDs[i]})
			edges = append(edges, [2]string{nodeIDs[i], nodeIDs[i+1]})
		}
	case TopologyStar:
		hub := nodeIDs[0]
		for i := 1; i < n; i++ {
			edges = append(edges, [2]string{nodeIDs[i], hub})
			edges = append(edges, [2]string{hub, nodeIDs[i]})
		}
	case TopologyRing:
		for i := 0; i < n; i++ {
			next := nodeIDs[(i+1)%n]
			edges = append(edges, [2]string{next, nodeIDs[i]})
		}
	default: // TopologyFullMesh
		for i := 0; i < n; i++ {
			for j := 0; j < n; j++ {
				if i != j {
					edges = append(edges, [2]string{nodeIDs[i], nodeIDs[j]})
				}
			}
		}
	}
	return edges
}
