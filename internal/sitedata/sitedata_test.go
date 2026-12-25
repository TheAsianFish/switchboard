package sitedata

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAsianFish/switchboard/internal/cacheeval"
)

const root = "../.."

// TestCommittedDataMatchesRawResults fails when the page's data was edited
// by hand or a result changed without `make site-data`.
func TestCommittedDataMatchesRawResults(t *testing.T) {
	t.Parallel()
	files, err := Build(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range files {
		got, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Error(err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from what eval/results gives; run `make site-data` and commit it", path)
		}
	}

	var p Parity
	if err := json.Unmarshal(files[ParityPath], &p); err != nil {
		t.Fatal(err)
	}
	var c Cache
	if err := json.Unmarshal(files[DataDir+"/cache.json"], &c); err != nil {
		t.Fatal(err)
	}
	checkLookups(t, &c, &p)
	changed := false
	for _, r := range p.Routes {
		changed = changed || r.Models[0] != r.Models[len(r.Models)-1]
	}
	if !changed {
		t.Error("no question's choice depends on the target")
	}
}

// checkLookups holds the cache's own answers against M14's committed
// cosines and number checks, which came from another program.
func checkLookups(t *testing.T, c *Cache, p *Parity) {
	t.Helper()
	pairs := map[string]cacheeval.PortVectorPair{}
	for _, x := range c.Pairs {
		pairs[x.ID] = x
	}
	first := map[float64]string{}
	for _, l := range p.Lookups {
		pair, near := pairs[l.Pair], l.Result.Nearest[0]
		if d := near.Similarity - pair.Cos; d > 1e-6 || d < -1e-6 {
			t.Errorf("%s: cosine %v, M14 has %v", l.Pair, near.Similarity, pair.Cos)
		}
		want := "miss"
		if near.Similarity >= l.Threshold && (!l.MatchNumbers || near.SameNumbers) {
			want = "hit-semantic"
		}
		if l.Result.Status != want {
			t.Errorf("%s at %v, guard %v: %s, want %s", l.Pair, l.Threshold, l.MatchNumbers, l.Result.Status, want)
		}
		if l.Pair == c.First && l.MatchNumbers {
			first[l.Threshold] = l.Result.Status
		}
	}
	// What the page opens on: a different question that a guessed
	// threshold serves and the calibrated one does not.
	if pairs[c.First].Same || first[c.Guess] != "hit-semantic" || first[c.Threshold] != "miss" {
		t.Errorf("the opening pair %s (same %v) gives %v", c.First, pairs[c.First].Same, first)
	}
}

// The quoted figures are typed in the code; RESULTS.md cites the same ones.
func TestQuotedFiguresAreInResults(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(filepath.Join(root, "RESULTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		meanCache.URL, fmt.Sprintf("hit precision of %.2f", meanCache.Precision), fmt.Sprintf("threshold of %.1f", meanCache.Threshold), meanCache.Read,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("RESULTS.md does not contain %q", want)
		}
	}
}
