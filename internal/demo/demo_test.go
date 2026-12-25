package demo_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/TheAsianFish/switchboard/internal/demo"
	"github.com/TheAsianFish/switchboard/internal/router"
)

func TestLookup(t *testing.T) {
	t.Parallel()
	// Cosine 0.96 between a and b, 0 between a and c.
	a := demo.Prompt{Text: "Add 2 and 3.", Vector: demo.Vector{1, 0, 0}}
	b := demo.Vector{0.96, 0.28, 0}
	far := demo.Prompt{Text: "Name a river.", Vector: demo.Vector{0, 0, 1}}
	tests := []struct {
		name      string
		sent      demo.Prompt
		threshold float64
		guard     bool
		status    string
		served    string
		same      bool
	}{
		{"above the threshold", demo.Prompt{Text: "Sum 2 and 3.", Vector: b}, 0.95, true, "hit-semantic", a.Text, true},
		{"below the threshold", demo.Prompt{Text: "Sum 2 and 3.", Vector: b}, 0.97, true, "miss", "", true},
		{"other numbers, guard on", demo.Prompt{Text: "Add 2 and 4.", Vector: b}, 0.95, true, "miss", "", false},
		{"other numbers, guard off", demo.Prompt{Text: "Add 2 and 4.", Vector: b}, 0.95, false, "hit-semantic", a.Text, false},
		{"the same text", demo.Prompt{Text: a.Text, Vector: a.Vector}, 0.95, true, "hit-exact", a.Text, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := demo.Lookup(context.Background(), demo.CacheRequest{
				Stored: []demo.Prompt{far, a}, Sent: tt.sent, Threshold: tt.threshold, MatchNumbers: tt.guard,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != tt.status || got.Served != tt.served {
				t.Errorf("got %s serving %q, want %s serving %q", got.Status, got.Served, tt.status, tt.served)
			}
			if len(got.Nearest) != 2 || got.Nearest[0].Prompt != a.Text || got.Nearest[0].SameNumbers != tt.same {
				t.Errorf("nearest = %+v", got.Nearest)
			}
			if !slices.Equal(got.Nearest[0].Numbers, []string{"2", "3"}) {
				t.Errorf("numbers = %v", got.Nearest[0].Numbers)
			}
		})
	}
}

// Two stored prompts that resemble each other must both be stored: the
// second would be a hit on the first at any real threshold.
func TestLookupStoresNearDuplicates(t *testing.T) {
	t.Parallel()
	v := demo.Vector{1, 0}
	got, err := demo.Lookup(context.Background(), demo.CacheRequest{
		Stored: []demo.Prompt{{Text: "one", Vector: v}, {Text: "two", Vector: v}},
		Sent:   demo.Prompt{Text: "three", Vector: v}, Threshold: 0.5,
	})
	if err != nil || len(got.Nearest) != 2 {
		t.Fatalf("nearest = %+v, %v", got.Nearest, err)
	}
}

func TestLookupErrors(t *testing.T) {
	t.Parallel()
	_, err := demo.Lookup(context.Background(), demo.CacheRequest{
		Stored: []demo.Prompt{{Text: "a", Vector: demo.Vector{1}}}, Sent: demo.Prompt{Text: "b", Vector: demo.Vector{1, 0}},
	})
	if err == nil || !strings.Contains(err.Error(), "dimensions") {
		t.Errorf("mismatched vectors: %v", err)
	}
}

func TestRoute(t *testing.T) {
	t.Parallel()
	w, err := router.Default()
	if err != nil {
		t.Fatal(err)
	}
	p := demo.Prompt{Text: "What is 2 + 2?", Vector: make(demo.Vector, w.Dimensions)}
	cheap, err := demo.Route(context.Background(), demo.RouteRequest{Prompt: p, Target: 0})
	if err != nil {
		t.Fatal(err)
	}
	best, err := demo.Route(context.Background(), demo.RouteRequest{Prompt: p, Target: 1})
	if err != nil {
		t.Fatal(err)
	}
	if cheap.Model != w.Candidates[0].Model || best.Model != w.Fallback || best.Reason != router.ReasonFallback || len(best.Probs) != len(w.Candidates) {
		t.Errorf("target 0: %+v; target 1: %+v", cheap, best)
	}
	p.Vector = p.Vector[1:]
	if _, err := demo.Route(context.Background(), demo.RouteRequest{Prompt: p}); err == nil {
		t.Error("a vector of the wrong length was routed")
	}
}

func TestVectorJSON(t *testing.T) {
	t.Parallel()
	want := demo.Vector{0, -1.5, 3.25e-7}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got demo.Vector
	if err := json.Unmarshal(b, &got); err != nil || !slices.Equal(got, want) {
		t.Errorf("round trip = %v, %v", got, err)
	}
	for _, bad := range []string{`1`, `"*"`, `"AAA="`} {
		if err := json.Unmarshal([]byte(bad), &got); err == nil {
			t.Errorf("%s decoded", bad)
		}
	}
}
