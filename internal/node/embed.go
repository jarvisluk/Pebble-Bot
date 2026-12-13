package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const maxNodeEmbedInputs = 128

type EmbedRPCRequest struct {
	Model  string   `json:"model"`
	Inputs []string `json:"inputs"`
}

type EmbedRPCResponse struct {
	Model   string      `json:"model"`
	Dims    int         `json:"dims"`
	Vectors [][]float32 `json:"vectors"`
}

func (a *Agent) execEmbed(ctx context.Context, rawArgs json.RawMessage) Result {
	a.mu.Lock()
	provider := a.embedProvider
	a.mu.Unlock()
	if provider == nil {
		return Result{OK: false, Error: "local embedding provider is not available on this device"}
	}
	var req EmbedRPCRequest
	if err := json.Unmarshal(rawArgs, &req); err != nil {
		return Result{OK: false, Error: "invalid embed arguments: " + err.Error()}
	}
	req.Model = strings.TrimSpace(req.Model)
	if len(req.Inputs) == 0 {
		out, _ := json.Marshal(EmbedRPCResponse{Model: req.Model})
		return Result{OK: true, Output: string(out)}
	}
	if len(req.Inputs) > maxNodeEmbedInputs {
		return Result{OK: false, Error: fmt.Sprintf("too many inputs: %d (max %d)", len(req.Inputs), maxNodeEmbedInputs)}
	}
	vecs, err := provider.Embed(ctx, req.Model, req.Inputs)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	dims := 0
	if len(vecs) > 0 {
		dims = len(vecs[0])
	}
	out, err := json.Marshal(EmbedRPCResponse{
		Model:   req.Model,
		Dims:    dims,
		Vectors: vecs,
	})
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true, Output: string(out)}
}

func (r *Registry) CallEmbed(ctx context.Context, nodeID, model string, inputs []string, timeout time.Duration) ([][]float32, error) {
	if r == nil {
		return nil, errors.New("node registry unavailable")
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	raw, err := json.Marshal(EmbedRPCRequest{
		Model:  strings.TrimSpace(model),
		Inputs: inputs,
	})
	if err != nil {
		return nil, err
	}
	res, _, err := r.Call(ctx, nodeID, "embed", raw, timeout)
	if err != nil {
		return nil, err
	}
	if res == nil || !res.OK {
		msg := "remote node embedding failed"
		if res != nil && strings.TrimSpace(res.Error) != "" {
			msg = strings.TrimSpace(res.Error)
		}
		return nil, errors.New(msg)
	}
	var out EmbedRPCResponse
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		return nil, fmt.Errorf("decode node embedding response: %w", err)
	}
	if len(out.Vectors) != len(inputs) {
		return nil, fmt.Errorf("node embedding count mismatch: got %d, want %d", len(out.Vectors), len(inputs))
	}
	return out.Vectors, nil
}
