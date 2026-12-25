// Package demo runs the gateway's semantic cache and router on prompts
// whose embeddings the caller already has. It is what the showcase page
// calls, compiled to WebAssembly (site/wasm); it holds no decision of its
// own, so that the page shows cache.Lookup and router.Route and not a copy
// of them.
package demo

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/TheAsianFish/switchboard/internal/cache"
	"github.com/TheAsianFish/switchboard/internal/core"
	"github.com/TheAsianFish/switchboard/internal/router"
)

// Vector is an embedding, base64 of little-endian float32 in JSON, the
// form M14's vector files use.
type Vector []float32

// MarshalJSON implements json.Marshaler.
func (v Vector) MarshalJSON() ([]byte, error) {
	raw := make([]byte, 0, 4*len(v))
	for _, x := range v {
		raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(x))
	}
	return json.Marshal(base64.StdEncoding.EncodeToString(raw))
}

// UnmarshalJSON implements json.Unmarshaler.
func (v *Vector) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("demo: vector: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return fmt.Errorf("demo: vector: %w", err)
	}
	if len(raw)%4 != 0 {
		return fmt.Errorf("demo: vector: %d bytes is not a whole number of float32", len(raw))
	}
	out := make(Vector, len(raw)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	*v = out
	return nil
}

// Prompt is a user turn with its embedding.
type Prompt struct {
	Text   string `json:"text"`
	Vector Vector `json:"vector"`
}

// precomputed is an embedder that answers with one known vector.
type precomputed struct {
	model  string
	vector Vector
}

func (p precomputed) Model() string { return p.model }

func (p precomputed) Embed(context.Context, []string) ([][]float32, error) {
	if len(p.vector) == 0 {
		return nil, errors.New("demo: the prompt has no vector")
	}
	return [][]float32{p.vector}, nil
}

// CacheRequest is one lookup: the prompts already answered, the prompt
// that arrives, and the two settings that decide.
type CacheRequest struct {
	Stored       []Prompt `json:"stored"`
	Sent         Prompt   `json:"sent"`
	Threshold    float64  `json:"threshold"`
	MatchNumbers bool     `json:"match_numbers"`
}

// CacheResult is what the cache did, and what it had to go on.
type CacheResult struct {
	// Status is the gateway's X-Switchboard-Cache-Status value.
	Status string `json:"status"`
	// Served is the stored prompt whose reply was served, on a hit.
	Served string `json:"served,omitempty"`
	// Nearest are the stored prompts by similarity, nearest first, hit or
	// not: the cache itself reports a similarity only on a hit.
	Nearest []Neighbour `json:"nearest"`
	// Numbers are the sent prompt's numbers as the number guard reads them.
	Numbers []string `json:"numbers"`
}

// Neighbour is a stored prompt beside the one that arrived.
type Neighbour struct {
	Prompt      string   `json:"prompt"`
	Similarity  float64  `json:"similarity"`
	Numbers     []string `json:"numbers"`
	SameNumbers bool     `json:"same_numbers"`
}

const (
	tenant = "visitor"
	ttl    = time.Hour
	// never is a threshold no cosine reaches, for storing a prompt that
	// resembles one already stored: the gateway stores only on a miss.
	never = 2
)

// Lookup fills an empty in-memory cache with the stored prompts through
// cache.Fill and looks the sent one up through cache.Lookup.
func Lookup(ctx context.Context, req CacheRequest) (CacheResult, error) {
	dims := len(req.Sent.Vector)
	kv := cache.NewMemoryKV(len(req.Stored)+1, time.Now)
	index := cache.NewMemoryIndex(dims, len(req.Stored)+1, time.Now)
	open := func(p Prompt, threshold float64) *cache.Cache {
		return cache.New(cache.Options{
			KV: kv, NewIndex: func(int) (cache.Index, error) { return index, nil },
			Embedder: precomputed{model: "browser", vector: p.Vector}, Threshold: threshold,
			MatchNumbers: req.MatchNumbers, TTL: ttl, Timeout: 10 * time.Second,
		})
	}
	up := cache.Upstream{Provider: "demo", Model: "demo"}
	for _, p := range req.Stored {
		if len(p.Vector) != dims {
			return CacheResult{}, fmt.Errorf("demo: %w: stored %d, sent %d", cache.ErrDimensions, len(p.Vector), dims)
		}
		c := open(p, never)
		l := c.Lookup(ctx, tenant, up, cache.ModeSemantic, request(p.Text))
		// The reply is the prompt itself, so a hit says whose reply it is.
		c.Fill(ctx, l, &core.Response{Text: p.Text, StopReason: core.StopEndTurn})
		c.Wait()
	}

	l := open(req.Sent, req.Threshold).Lookup(ctx, tenant, up, cache.ModeSemantic, request(req.Sent.Text))
	res := CacheResult{Status: string(l.Status), Nearest: []Neighbour{}, Numbers: numbers(req.Sent.Text)}
	if l.Response != nil {
		res.Served = l.Response.Text
	}
	keys, ok := cache.KeysFor(tenant, up, request(req.Sent.Text))
	if !ok {
		return CacheResult{}, errors.New("demo: the prompt cannot be cached")
	}
	matches, err := index.Search(ctx, cache.Query{Namespace: keys.Namespace, Context: keys.Context, Vector: req.Sent.Vector, K: 3})
	if err != nil {
		return CacheResult{}, fmt.Errorf("demo: %w", err)
	}
	for _, m := range matches {
		var e struct {
			Prompt string `json:"prompt"`
		}
		if err := json.Unmarshal(m.Payload, &e); err != nil {
			return CacheResult{}, fmt.Errorf("demo: stored entry: %w", err)
		}
		res.Nearest = append(res.Nearest, Neighbour{
			Prompt: e.Prompt, Similarity: m.Similarity,
			Numbers: numbers(e.Prompt), SameNumbers: cache.SameNumbers(e.Prompt, req.Sent.Text),
		})
	}
	return res, nil
}

func request(text string) *core.Request {
	return &core.Request{Model: "demo", Messages: []core.Message{{Role: core.RoleUser, Text: text}}}
}

func numbers(text string) []string {
	if n := cache.Numbers(text); n != nil {
		return n
	}
	return []string{}
}

// RouteRequest asks the router for a model.
type RouteRequest struct {
	Prompt
	Target float64 `json:"target"`
}

// RouteResult is the router's decision.
type RouteResult struct {
	Model  string `json:"model"`
	Reason string `json:"reason"`
	// Probs is P(correct) per candidate, cheapest first.
	Probs []float64 `json:"probs"`
}

// weights parses the built-in weights once: the page routes on every step
// of a slider.
var weights = sync.OnceValues(router.Default)

// Route sends the prompt through the router with the weights built into
// the gateway.
func Route(ctx context.Context, req RouteRequest) (RouteResult, error) {
	w, err := weights()
	if err != nil {
		return RouteResult{}, fmt.Errorf("demo: %w", err)
	}
	r, err := router.New(w, precomputed{model: w.Embedding, vector: req.Vector}, router.Options{Target: max(req.Target, 0)})
	if err != nil {
		return RouteResult{}, fmt.Errorf("demo: %w", err)
	}
	d, err := r.Route(ctx, request(req.Text), nil)
	if err != nil {
		return RouteResult{}, fmt.Errorf("demo: %w", err)
	}
	if d.Err != nil {
		// The gateway falls back to the best model; the page would show a
		// choice nobody predicted.
		return RouteResult{}, fmt.Errorf("demo: %w", d.Err)
	}
	return RouteResult{Model: d.Model, Reason: d.Reason, Probs: d.Probs}, nil
}
