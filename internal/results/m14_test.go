package results

import (
	"compress/gzip"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAsianFish/switchboard/internal/bench"
	"github.com/TheAsianFish/switchboard/internal/cacheeval"
)

// portSummary is a run in which every hypothesis holds, exactly at its
// bar where the bar is inclusive.
func portSummary() cacheeval.PortSummary {
	point := func(hits, falseHits int) cacheeval.SweepPoint {
		return cacheeval.SweepPoint{HitRate: cacheeval.Wilson(hits, 1000), FalseHitRate: cacheeval.Wilson(falseHits, 1000)}
	}
	arm := func(name string, p99 float64, ref, own cacheeval.SweepPoint) cacheeval.PortArm {
		return cacheeval.PortArm{Name: name, Build: &cacheeval.PortBuild{Bytes: 23e6}, ChangedSide: []int{0, 0},
			Diffs:       []cacheeval.PortDiff{{Set: cacheeval.AllSets, Pairs: 2000, AbsP99: p99}},
			AtReference: []cacheeval.SweepPoint{ref, point(0, 0)},
			Own:         cacheeval.Joint{Found: true, Threshold: 0.99, PerSet: []cacheeval.SweepPoint{own, point(0, 0)}}}
	}
	cross := func(a, b string, p99 float64) cacheeval.PortCross {
		return cacheeval.PortCross{A: a, B: b, Diffs: []cacheeval.PortDiff{{Set: cacheeval.AllSets, Pairs: 2000, AbsP99: p99}}}
	}
	return cacheeval.PortSummary{
		Target: 0.01, ReferenceThreshold: 0.9989, Sets: []string{cacheeval.SetPAWS, cacheeval.SetGSM},
		Arms: []cacheeval.PortArm{
			arm(cacheeval.ArmCommitted, 0, point(36, 6), point(36, 6)),
			arm(cacheeval.ArmOllamaBatch, 0.00001, point(36, 6), point(36, 6)),
			arm(cacheeval.ArmFP32, 0.0004, point(37, 10), point(36, 6)),
			arm(cacheeval.ArmINT8, 0.02, point(9, 1), point(17, 6)),
		},
		Crosses:  []cacheeval.PortCross{cross(cacheeval.ArmFP32Native, cacheeval.ArmFP32, 0.00001), cross(cacheeval.ArmINT8Native, cacheeval.ArmINT8, 0.006)},
		Showcase: cacheeval.PortShowcase{Arm: cacheeval.ArmINT8, Threshold: 0.99},
	}
}

func TestM14Checks(t *testing.T) {
	t.Parallel()
	held := func(s cacheeval.PortSummary) string {
		t.Helper()
		checks, err := m14Checks(&s)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range checks {
			out = append(out, c.Held)
		}
		return strings.Join(out, " ")
	}
	tests := []struct {
		name   string
		change func(*cacheeval.PortSummary)
		want   string
	}{
		{"all hold", func(*cacheeval.PortSummary) {}, "yes yes yes yes yes"},
		{"Ollama does not repeat", func(s *cacheeval.PortSummary) { s.Arms[1].Diffs[0].AbsP99 = 0.000011 }, "no yes yes yes yes"},
		{"fp32 drifts", func(s *cacheeval.PortSummary) { s.Arms[2].Diffs[0].AbsP99 = 0.0005 }, "yes no yes yes yes"},
		{"fp32 breaks the bound", func(s *cacheeval.PortSummary) { s.Arms[2].AtReference[0].FalseHitRate = cacheeval.Wilson(11, 1000) }, "yes no yes yes yes"},
		{"fp32 leaves Q3's interval", func(s *cacheeval.PortSummary) { s.Arms[2].AtReference[0].HitRate = cacheeval.Wilson(60, 1000) }, "yes no yes yes yes"},
		{"int8 keeps 1%", func(s *cacheeval.PortSummary) { s.Arms[3].AtReference[0].HitRate = cacheeval.Wilson(10, 1000) }, "yes yes no yes yes"},
		{"int8 recovers half", func(s *cacheeval.PortSummary) { s.Arms[3].Own.PerSet[0].HitRate = cacheeval.Wilson(18, 1000) }, "yes yes yes no yes"},
		{"int8 is portable", func(s *cacheeval.PortSummary) { s.Crosses[1].Diffs[0].AbsP99 = 0.001 }, "yes yes yes yes no"},
		{"fp32 is not portable", func(s *cacheeval.PortSummary) { s.Crosses[0].Diffs[0].AbsP99 = 0.0001 }, "yes yes yes yes no"},
	}
	for _, tt := range tests {
		s := portSummary()
		tt.change(&s)
		if got := held(s); got != tt.want {
			t.Errorf("%s: held = %q, want %q", tt.name, got, tt.want)
		}
	}
	s := portSummary()
	s.Arms = s.Arms[:3]
	if _, err := m14Checks(&s); err == nil {
		t.Error("a run without int8 was judged")
	}
}

func TestM14Trace(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, M14TraceDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Ten requests, three of them hits at 2 ms when the cache is on; the
	// rest take 22 ms. The warm-up request is not counted.
	run := func(name string, on bool, miss float64) {
		t.Helper()
		write(filepath.Join(dir, name+".json"), bench.Result{Config: bench.ConfigEcho{Rate: 200, Repeat: 0.3, RepeatPool: 50}})
		f, err := os.Create(filepath.Join(dir, name+".jsonl.gz"))
		if err != nil {
			t.Fatal(err)
		}
		z := gzip.NewWriter(f)
		enc := json.NewEncoder(z)
		for i := range 11 {
			r := bench.Record{I: i, Warmup: i == 0, Outcome: bench.OutcomeOK, Cache: "skip"}
			ms := miss
			if on {
				r.Cache = "miss"
				if i > 7 {
					r.Cache, ms = "hit-exact", 2
				}
			}
			if i == 0 {
				ms = 900
			}
			r.TTFTMS = &ms
			if err := enc.Encode(r); err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "meta.json"), M14TraceMeta{Commit: "abc"})
	run("off", false, 22)
	run("on", true, 22.5)
	run("off-2", false, 22.2)
	tr, err := loadM14Trace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tr.HitShare != "30.0%" || tr.PredictedMean != "-6.15" || tr.MeasuredMean != "-5.65" || tr.RepeatMean != "+0.20" || tr.P99Change != "+0.50" {
		t.Errorf("trace = %+v", tr)
	}
	if len(tr.Rows) != 5 || tr.Rows[2].Requests != "3" || tr.Rows[2].P50 != "2.00" || tr.Rows[3].Mean != "22.50" || tr.BreakEven != nil {
		t.Errorf("rows = %+v", tr.Rows)
	}
	if got, err := loadM14(t.TempDir(), nil); got != nil || err != nil {
		t.Errorf("nothing measured: %+v, %v", got, err)
	}
}

func TestM14BreakEven(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	b, err := json.Marshal(cacheeval.Summary{
		Chosen: cacheeval.Chosen{Model: "m", Threshold: 0.99},
		Joints: []cacheeval.Joint{{Model: "m", Guard: true, Found: true, Threshold: 0.99,
			PerSet: []cacheeval.SweepPoint{{HitRate: cacheeval.Wilson(50, 1000)}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, cacheeval.SummaryFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	q1 := &Q1{Breakdown: &Q1Breakdown{Steps: []StepRow{{Stage: "+ semantic", embeds: true, TTFTP50: Est{ok: true, v: 40}}}}}
	got, err := m14BreakEven(dir, q1, "2.00")
	if err != nil {
		t.Fatal(err)
	}
	// At the printed first token, the mean with the lookup equals the
	// mean without it.
	for i, r := range m14Shares {
		first := 2 + 40/(0.05*r)
		with := 40 + 0.05*r*2 + (1-0.05*r)*first
		if math.Abs(with-first) > 1e-9 {
			t.Errorf("share %v: %v with the lookup, %v without", r, with, first)
		}
		if want := num(math.Round(first/100) / 10); strings.TrimSuffix(got.Rows[i].Seconds, ".0") != want {
			t.Errorf("share %v: printed %s s, want %s", r, got.Rows[i].Seconds, want)
		}
	}
	if got, err := m14BreakEven(dir, nil, "2.00"); got != nil || err != nil {
		t.Errorf("without Q1: %+v, %v", got, err)
	}
}

func TestSignTest(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		a, b int
		want float64
	}{{0, 0, 1}, {5, 5, 1}, {0, 5, 0.0625}, {8, 2, 0.109375}} {
		if got := signTest(tt.a, tt.b); math.Abs(got-tt.want) > 1e-9 {
			t.Errorf("signTest(%d, %d) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}
