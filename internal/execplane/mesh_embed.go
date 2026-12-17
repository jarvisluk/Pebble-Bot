package execplane

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/fxamacker/cbor/v2"
	"io"
	"strings"
	"sync"
	"time"
)

const maxMeshEmbedFrameBytes, maxMeshEmbedInputs, defaultMeshEmbedTimeout, meshEmbedAuthGraceReadTO = 8 << 20, 128, 45 * time.Second, 10 * time.Second

var meshEmbedCBOREnc, _ = cbor.CanonicalEncOptions().EncMode()
var meshEmbedCBORDec, _ = cbor.DecOptions{MaxArrayElements: 65536, MaxMapPairs: 256}.DecMode()

type MeshEmbedRequest struct {
	Model  string   `cbor:"1,keyasint"`
	Inputs []string `cbor:"2,keyasint"`
}
type MeshEmbedResponse struct {
	OK      bool        `cbor:"1,keyasint"`
	Model   string      `cbor:"2,keyasint,omitempty"`
	Dims    int         `cbor:"3,keyasint,omitempty"`
	Vectors [][]float32 `cbor:"4,keyasint,omitempty"`
	Error   string      `cbor:"5,keyasint,omitempty"`
}
type MeshEmbedHandler func(ctx context.Context, model string, inputs []string) ([][]float32, error)
type MeshEmbedAuthorizer func(peer mesh.PeerID, req MeshEmbedRequest) error
type MeshEmbedServer struct {
	handler MeshEmbedHandler
	auth    MeshEmbedAuthorizer
	mu      sync.Mutex
	node    *mesh.Node
	closed  bool
}

func NewMeshEmbedServer(handler MeshEmbedHandler, auth MeshEmbedAuthorizer) *MeshEmbedServer {
	return &MeshEmbedServer{handler: handler, auth: auth}
}
func (s *MeshEmbedServer) AttachToNode(n *mesh.Node) {
	if s == nil || n == nil {
		return
	}
	s.mu.Lock()
	s.node = n
	s.mu.Unlock()
	n.HandleStream(mesh.StreamEmbedding, s.handleStream)
}
func (s *MeshEmbedServer) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	n := s.node
	s.node = nil
	s.mu.Unlock()
	zzIf(n != nil, func() { n.HandleStream(mesh.StreamEmbedding, nil) })
}
func writeMeshEmbedPayload(w io.Writer, v any) error {
	raw, err := meshEmbedCBOREnc.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal mesh embed frame: %w", err)
	}
	if len(raw) > maxMeshEmbedFrameBytes {
		return fmt.Errorf("mesh embed frame exceeds %d bytes", maxMeshEmbedFrameBytes)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(raw) > 0 {
		if _, err := w.Write(raw); err != nil {
			return err
		}
	}
	return nil
}
func readMeshEmbedPayload(r io.Reader, out any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || int(n) > maxMeshEmbedFrameBytes {
		return fmt.Errorf("invalid mesh embed frame size %d", n)
	}
	var buf []byte
	var pooled *[]byte
	if int(n) <= maxPooledMeshBufBytes {
		pooled = meshTurnReadBufPool.Get().(*[]byte)
		if cap(*pooled) < int(n) {
			*pooled = make([]byte, n)
		} else {
			*pooled = (*pooled)[:n]
		}
		buf = *pooled
	} else {
		buf = make([]byte, n)
	}
	if _, err := io.ReadFull(r, buf); err != nil {
		if pooled != nil {
			meshTurnReadBufPool.Put(pooled)
		}
		return err
	}
	err := meshEmbedCBORDec.Unmarshal(buf, out)
	if pooled != nil {
		meshTurnReadBufPool.Put(pooled)
	}
	return err
}
func (s *MeshEmbedServer) handleStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	defer func() { _ = stream.Close() }()
	var req MeshEmbedRequest
	if err := readMeshEmbedPayload(stream, &req); err != nil {
		_ = writeMeshEmbedPayload(stream, MeshEmbedResponse{OK: false, Error: "invalid embedding request"})
		return
	}
	if req.Model = strings.TrimSpace(req.Model); len(req.Inputs) == 0 {
		_ = writeMeshEmbedPayload(stream, MeshEmbedResponse{OK: true, Model: req.Model})
		return
	}
	if len(req.Inputs) > maxMeshEmbedInputs {
		_ = writeMeshEmbedPayload(stream, MeshEmbedResponse{OK: false, Error: fmt.Sprintf("too many inputs: %d (max %d)", len(req.Inputs), maxMeshEmbedInputs)})
		return
	}
	if s.auth != nil {
		if err := s.auth(peer, req); err != nil {
			_ = writeMeshEmbedPayload(stream, MeshEmbedResponse{OK: false, Error: err.Error()})
			return
		}
	}
	if s.handler == nil {
		_ = writeMeshEmbedPayload(stream, MeshEmbedResponse{OK: false, Error: "embedding service unavailable"})
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, defaultMeshEmbedTimeout)
	defer cancel()
	vecs, err := s.handler(runCtx, req.Model, req.Inputs)
	if err != nil {
		_ = writeMeshEmbedPayload(stream, MeshEmbedResponse{OK: false, Error: err.Error()})
		return
	}
	dims := 0
	zzIf(len(vecs) > 0, func() { dims = len(vecs[0]) })
	_ = writeMeshEmbedPayload(stream, MeshEmbedResponse{OK: true, Model: req.Model, Dims: dims, Vectors: vecs})
}
func CallMeshEmbed(ctx context.Context, n *mesh.Node, peer mesh.PeerID, model string, inputs []string) ([][]float32, error) {
	if n == nil || peer.IsZero() {
		return nil, errors.New("mesh node or peer unavailable")
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	zzIf(ctx == nil, func() { ctx = context.Background() })
	stream, err := n.OpenStream(ctx, peer, mesh.StreamEmbedding)
	if err != nil {
		return nil, fmt.Errorf("open mesh embedding stream: %w", err)
	}
	defer func() { _ = stream.Close() }()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = stream.Close()
		case <-done:
		}
	}()
	req := MeshEmbedRequest{Model: strings.TrimSpace(model), Inputs: inputs}
	if err := writeMeshEmbedPayload(stream, req); err != nil {
		return nil, fmt.Errorf("send mesh embedding request: %w", err)
	}
	var resp MeshEmbedResponse
	if err := readMeshEmbedPayload(stream, &resp); err != nil {
		return nil, fmt.Errorf("read mesh embedding response: %w", err)
	}
	if !resp.OK {
		msg := cmp.Or(strings.TrimSpace(resp.Error), "remote mesh embedding failed")
		return nil, errors.New(msg)
	}
	if len(resp.Vectors) != len(inputs) {
		return nil, fmt.Errorf("mesh embedding count mismatch: got %d, want %d", len(resp.Vectors), len(inputs))
	}
	return resp.Vectors, nil
}
