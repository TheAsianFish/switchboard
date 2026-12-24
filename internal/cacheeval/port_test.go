package cacheeval

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestThresholdsFrom(t *testing.T) {
	t.Parallel()
	g := thresholdsFrom(0.95)
	if len(g) != 180+501 || g[0] != 0.5 || g[180] != 0.95 || g[181] != 0.9501 || g[len(g)-1] != 1 {
		t.Fatalf("grid has %d points, starts %v, fine part starts %v %v, ends %v", len(g), g[0], g[180], g[181], g[len(g)-1])
	}
	if !slices.IsSorted(g) {
		t.Error("grid is not ascending")
	}
	// Every threshold Q3 can pick is on this grid too.
	for _, q := range Thresholds() {
		if !slices.Contains(g, q) {
			t.Errorf("Q3's threshold %v is not on the port grid", q)
		}
	}
}

func TestDiffStats(t *testing.T) {
	t.Parallel()
	d := make([]float64, 100)
	for i := range d {
		d[i] = -0.001
	}
	d[7] = 0.5
	d[8] = -0.02
	got := diffStats("s", d)
	want := PortDiff{Set: "s", Pairs: 100, Mean: 0.00382, SD: 0.0499, AbsP50: 0.001, AbsP99: 0.02, AbsMax: 0.5}
	got.SD = math.Round(got.SD*1e4) / 1e4
	if got != want {
		t.Errorf("diffStats = %+v, want %+v", got, want)
	}
	if got := diffStats("none", nil); got != (PortDiff{Set: "none"}) {
		t.Errorf("no pairs: %+v", got)
	}
}

// portFixture is a reference run and one run per arm. Positives sit at
// 0.97 and 0.999, negatives at 0.96; every int8 arm is shifted down by
// 0.01 and reports the given size.
func portFixture(shift func(arm string, i int, cos float64) float64) (sims, ref []Sims) {
	base := func() []SimPair {
		var out []SimPair
		for _, p := range concat(pairs(100, true, 0.999, true), pairs(100, true, 0.97, true), pairs(800, false, 0.96, true)) {
			p.ID = fmt.Sprint(len(out))
			out = append(out, p)
		}
		return out
	}
	for _, set := range []string{SetPAWS, SetGSM} {
		ref = append(ref, Sims{Model: "m", Set: set, Pairs: base()})
	}
	size := map[string]int64{"fp32": 90, "fp16": 45, "int8": 23}
	for _, a := range portArms {
		for _, set := range []string{SetPAWS, SetGSM} {
			s := Sims{Model: a.name, Set: set, Build: &PortBuild{Bytes: size[a.build]}, Pairs: base()}
			for i := range s.Pairs {
				s.Pairs[i].Cos = shift(a.name, i, s.Pairs[i].Cos)
			}
			sims = append(sims, s)
		}
	}
	return sims, ref
}

func TestPortSummarise(t *testing.T) {
	t.Parallel()
	sets := []string{SetPAWS, SetGSM}
	int8 := func(a string) bool { return strings.HasPrefix(a, "int8") }

	// A shift shared by every pair: the reference threshold loses hits on
	// int8, and its own threshold gets all of them back.
	sims, ref := portFixture(func(a string, _ int, cos float64) float64 {
		if int8(a) {
			return cos - 0.01
		}
		return cos
	})
	s, err := PortSummarise(sims, ref, sets, 0.9601, 0.01)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Arms) != len(portArms)+1 || s.Arms[0].Name != ArmCommitted || s.Arms[0].Diffs != nil {
		t.Fatalf("arms = %+v", s.Arms)
	}
	fp32, q := s.Arm(ArmFP32), s.Arm(ArmINT8)
	if fp32.Own.Threshold != 0.9601 || fp32.Own.PerSet[0].HitRate.K != 200 || fp32.ChangedSide[0] != 0 {
		t.Errorf("fp32 = %+v", fp32)
	}
	if q.AtReference[0].HitRate.K != 100 || q.ChangedSide[0] != 100 || q.Own.Threshold != 0.9501 || q.Own.PerSet[0].HitRate.K != 200 {
		t.Errorf("int8 = %+v", q)
	}
	if d := q.Diffs[2]; d.Set != AllSets || d.Pairs != 2000 || d.Mean != -0.01 || d.SD != 0 || d.AbsP99 != 0.01 {
		t.Errorf("int8 difference = %+v", d)
	}
	if s.Showcase.Arm != ArmINT8 || !s.Showcase.Qualifies || s.Showcase.Threshold != 0.9501 {
		t.Errorf("showcase = %+v", s.Showcase)
	}
	x := s.Crosses[3]
	if x.A != ArmINT8 || x.B != ArmFP32 || x.Both != 200 || x.OnlyA+x.OnlyB != 0 || x.AAtB[0].HitRate.K != 100 || x.BAtA[0].FalseHitRate.K != 800 {
		t.Errorf("int8 against fp32 = %+v", x)
	}
	// Only the 100 positives per set that fp32 scores 0.999 are near.
	if x.Near.Pairs != 200 || x.Near.Mean != -0.01 || x.Near.SD != 0 {
		t.Errorf("int8 against fp32 near the threshold = %+v", x.Near)
	}

	// An error that differs from pair to pair: some negatives rise above
	// the lower positives, so recalibrating costs int8 half its hits, and
	// the page falls through to fp16.
	sims, ref = portFixture(func(a string, i int, cos float64) float64 {
		if int8(a) && i >= 200 && i%4 == 0 {
			return cos + 0.02
		}
		return cos
	})
	if s, err = PortSummarise(sims, ref, sets, 0.9601, 0.01); err != nil {
		t.Fatal(err)
	}
	if q := s.Arm(ArmINT8); q.Own.Threshold != 0.9801 || q.Own.PerSet[0].HitRate.K != 100 {
		t.Errorf("int8 = %+v", q.Own)
	}
	if s.Showcase.Arm != ArmFP16 || !s.Showcase.Qualifies {
		t.Errorf("showcase = %+v", s.Showcase)
	}
	if x := s.Crosses[3]; x.Both != 100 || x.OnlyB != 100 || x.OnlyA != 0 {
		t.Errorf("int8 against fp32 = %+v", x)
	}

	// Nothing but fp32 keeps the hit rate: int8, marked as not qualifying.
	sims, ref = portFixture(func(a string, i int, cos float64) float64 {
		if !strings.HasPrefix(a, "fp32") && i >= 200 && i%4 == 0 {
			return cos + 0.02
		}
		return cos
	})
	if s, err = PortSummarise(sims, ref, sets, 0.9601, 0.01); err != nil {
		t.Fatal(err)
	}
	if s.Showcase.Arm != ArmINT8 || s.Showcase.Qualifies {
		t.Errorf("showcase = %+v", s.Showcase)
	}

	sims[0].Pairs[3].ID = "other"
	if _, err := PortSummarise(sims, ref, sets, 0.9601, 0.01); err == nil {
		t.Error("runs over different pairs were compared")
	}
}

func TestSetDiffs(t *testing.T) {
	t.Parallel()
	ref := []Sims{{Set: SetPAWS, Pairs: []SimPair{{ID: "a", Cos: 0.9}, {ID: "b", Cos: 0.8}}}}
	s := Sims{Set: SetPAWS, Pairs: []SimPair{{ID: "a", Cos: 0.85}}}
	if err := setDiffs(&s, ref); err != nil || *s.Pairs[0].Diff != -0.05 {
		t.Errorf("diff %v, %v", s.Pairs[0].Diff, err)
	}
	s.Pairs[0].ID = "b"
	if err := setDiffs(&s, ref); err == nil {
		t.Error("a pair was compared with another pair")
	}
}

func TestSelectPairs(t *testing.T) {
	t.Parallel()
	var ps []Pair
	var rs []SimPair
	for i := range 60 {
		id := fmt.Sprint(i)
		ps = append(ps, Pair{ID: id, Same: i%2 == 0})
		rs = append(rs, SimPair{ID: id, Cos: 0.96, Exact: i == 0})
	}
	rs[1].Cos = 0.94
	got := selectPairs(map[string][]Pair{SetPAWS: ps}, []Sims{{Set: SetPAWS, Pairs: rs}}, []string{SetPAWS, SetGSM})
	if len(got) != 2*selectPerKind || got["0"] || got["1"] || !got["2"] || !got["3"] || !got["17"] || got["19"] {
		t.Errorf("selected %v", got)
	}
}

func TestReferenceThreshold(t *testing.T) {
	t.Parallel()
	q3 := Summary{Joints: []Joint{{Model: "m", Found: true, Threshold: 1}, {Model: "m", Guard: true, Found: true, Threshold: 0.99}}}
	if v, err := referenceThreshold(q3, "m"); err != nil || v != 0.99 {
		t.Errorf("threshold %v, %v", v, err)
	}
	if _, err := referenceThreshold(q3, "other"); err == nil {
		t.Error("a model Q3 did not run has a threshold")
	}
}

func TestVectorRoundTrip(t *testing.T) {
	t.Parallel()
	v := []float32{0, -1.5, 3.25e-8}
	got, err := decodeVector(encodeVector(v))
	if err != nil || !reflect.DeepEqual(got, v) {
		t.Errorf("%v, %v", got, err)
	}
	for _, bad := range []string{"!", "AAA="} {
		if _, err := decodeVector(bad); err == nil {
			t.Errorf("decoded %q", bad)
		}
	}
}

// TestHelperEmbedder is not a test: TestNodeEmbedder runs this binary as
// the embedder process. It answers a text with its length and that length
// as a one-element vector, and dies on the text "die".
func TestHelperEmbedder(_ *testing.T) {
	if flag.Arg(0) != "embedder" {
		return
	}
	fmt.Println(`{"file":"f","sha256":"s","bytes":7,"runtime":"r"}`)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var text string
		if json.Unmarshal(in.Bytes(), &text) != nil || text == "die" {
			os.Exit(3)
		}
		fmt.Printf("{\"tokens\":%d,\"vector\":%q}\n", len(text), encodeVector([]float32{float32(len(text))}))
	}
	os.Exit(0)
}

func TestNodeEmbedder(t *testing.T) {
	t.Parallel()
	start := func() *nodeEmbedder {
		t.Helper()
		n, err := startNode(context.Background(), "arm", os.Args[0], "-test.run=^TestHelperEmbedder$", "embedder")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	n := start()
	v, err := n.Embed(context.Background(), []string{"four", "a\nb\u2028"})
	if err != nil || !reflect.DeepEqual(v, [][]float32{{4}, {6}}) {
		t.Errorf("vectors %v, %v", v, err)
	}
	if n.build.MaxTokens != 6 || n.build.Bytes != 7 || n.Model() != "arm" {
		t.Errorf("build %+v", n.build)
	}
	if err := n.Close(); err != nil {
		t.Error(err)
	}
	n = start()
	if _, err := n.Embed(context.Background(), []string{"die"}); err == nil {
		t.Error("a dead embedder returned vectors")
	}
	if err := n.Close(); err == nil {
		t.Error("a non-zero exit was not reported")
	}
}

// The committed summary is what the committed raw files give.
func TestCommittedPortSummary(t *testing.T) {
	t.Parallel()
	const dir, q3 = "../../eval/results/m14-cache-port", "../../eval/results/q3-cache"
	committed, err := os.ReadFile(dir + "/" + SummaryFile)
	if os.IsNotExist(err) {
		t.Skip("not measured yet")
	}
	if err != nil {
		t.Fatal(err)
	}
	sets := []string{SetPAWS, SetGSM}
	names := make([]string, len(portArms))
	for i, a := range portArms {
		names[i] = a.name
	}
	sims, err := loadSims(dir, names, sets)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := loadSims(q3, []string{"all-minilm"}, sets)
	if err != nil {
		t.Fatal(err)
	}
	var summary Summary
	if err := readJSONFile(q3+"/"+SummaryFile, &summary); err != nil {
		t.Fatal(err)
	}
	threshold, err := referenceThreshold(summary, "all-minilm")
	if err != nil {
		t.Fatal(err)
	}
	s, err := PortSummarise(sims, ref, sets, threshold, summary.Target)
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/" + SummaryFile
	if err := writeJSON(path, s); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, committed) {
		t.Error("summary.json differs from its raw files; run `switchboard eval cache-port --from-sims`")
	}
}
