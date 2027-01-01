package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func buildBatchEmbeddingResponse(batchSize, dim int) []byte {
	type item struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}
	type resp struct {
		Data []item `json:"data"`
	}
	data := make([]item, batchSize)
	for i := 0; i < batchSize; i++ {
		vec := make([]float32, dim)
		for j := 0; j < dim; j++ {
			vec[j] = float32((i*dim+j)%17) * 0.05
		}
		data[i] = item{Index: i, Embedding: vec}
	}
	raw, err := json.Marshal(resp{Data: data})
	if err != nil {
		panic(err)
	}
	return raw
}

func BenchmarkPerf20270101c_EmbeddingClientEmbed_Batch32(b *testing.B) {
	const batchSize = 32
	const dim = 256
	respBytes := buildBatchEmbeddingResponse(batchSize, dim)
	inputs := make([]string, batchSize)
	for i := range inputs {
		inputs[i] = "pebble durable memory embedding benchmark input text payload for serialization and response buffering"
	}
	client := NewEmbeddingClient(EmbeddingConfig{
		Enabled:    true,
		BaseURL:    "http://127.0.0.1:1/v1",
		Model:      "bench-embed-v1",
		Dimensions: dim,
	})
	client.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(respBytes)),
				Header:        http.Header{"Content-Type": []string{"application/json"}},
				Body:          io.NopCloser(bytes.NewReader(respBytes)),
			}, nil
		}),
	}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		vecs, err := client.Embed(ctx, inputs)
		if err != nil || len(vecs) != batchSize || len(vecs[0]) != dim {
			b.Fatalf("Embed failed: len=%d err=%v", len(vecs), err)
		}
	}
}

func TestPerf20270101c_EmbeddingClientPayloadAndSorting(t *testing.T) {
	ctx := context.Background()
	var capturedBody []byte
	outOfOrderResp := []byte(`{"data":[{"index":1,"embedding":[2.0,3.0]},{"index":0,"embedding":[1.0,0.5]}]}`)
	client := NewEmbeddingClient(EmbeddingConfig{
		Enabled: true,
		BaseURL: "http://127.0.0.1:1/v1",
		Model:   "test-model",
	})
	client.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			capturedBody, _ = io.ReadAll(r.Body)
			_ = r.Body.Close()
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: -1,
				Header:        http.Header{"Content-Type": []string{"application/json"}},
				Body:          io.NopCloser(bytes.NewReader(outOfOrderResp)),
			}, nil
		}),
	}
	vecs, err := client.Embed(ctx, []string{"a", "b"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if bytes.Contains(capturedBody, []byte(`"dimensions"`)) {
		t.Fatalf("expected dimensions omitted when <= 0, got %s", string(capturedBody))
	}
	if len(vecs) != 2 || vecs[0][0] != 1.0 || vecs[1][0] != 2.0 {
		t.Fatalf("unexpected sorted vecs: %+v", vecs)
	}
	client.cfg.Dimensions = 2
	if _, err := client.Embed(ctx, []string{"a", "b"}); err != nil {
		t.Fatalf("Embed with dimensions: %v", err)
	}
	if !bytes.Contains(capturedBody, []byte(`"dimensions":2`)) {
		t.Fatalf("expected dimensions:2 in request body, got %s", string(capturedBody))
	}
}
