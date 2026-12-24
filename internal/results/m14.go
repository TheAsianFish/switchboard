package results

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/TheAsianFish/switchboard/internal/bench"
	"github.com/TheAsianFish/switchboard/internal/cacheeval"
	"github.com/TheAsianFish/switchboard/internal/stalleval"
)

// M14's result directories: the Q3 pairs under other builds of the
// embedder, and the recorded load with the exact cache off and on.
const (
	M14PortDir  = "m14-cache-port"
	M14TraceDir = "m14-cache-trace"
)

// M14 is whether the semantic cache's threshold belongs to the model or
// to one build of it, and the cache-off and cache-on recording.
type M14 struct {
	Port     *M14Port
	Trace    *M14Trace
	Headline string
}

// M14Port is the embedder builds.
type M14Port struct {
	S         cacheeval.PortSummary
	Threshold string
	Rows      []M14Row
	Crosses   []M14Cross
	Checks    []M11Check
	Hardware  string
	Date      string
	// Pairs is how many pairs every arm embedded.
	Pairs string
	// MaxTokens is the longest text any ONNX arm embedded.
	MaxTokens int
	// Showcase is the build the browser page uses, in words.
	Showcase string
	// OwnRatio is int8's PAWS hit rate at its own threshold over fp32's.
	OwnRatio string
}

// Row is the named build's row.
func (p *M14Port) Row(name string) (M14Row, error) {
	for _, r := range p.Rows {
		if r.Name == name {
			return r, nil
		}
	}
	return M14Row{}, fmt.Errorf("no build %s", name)
}

// Cross is arm a against arm b.
func (p *M14Port) Cross(a, b string) (M14Cross, error) {
	for _, x := range p.Crosses {
		if x.A == a && x.B == b {
			return x, nil
		}
	}
	return M14Cross{}, fmt.Errorf("no comparison of %s and %s", a, b)
}

// signTest is the exact two-sided sign test's p-value for a and b
// discordant pairs.
func signTest(a, b int) float64 {
	n, k := a+b, min(a, b)
	if n == 0 {
		return 1
	}
	logFact := func(x int) float64 { v, _ := math.Lgamma(float64(x) + 1); return v }
	var tail float64
	for i := range k + 1 {
		tail += math.Exp(logFact(n) - logFact(i) - logFact(n-i) - float64(n)*math.Ln2)
	}
	return min(1, 2*tail)
}

// M14Row is one build.
type M14Row struct {
	Name, File, Size, Runtime             string
	Mean, SD, P50, P99, Max               string
	Changed                               string
	RefHit, RefFalse                      string
	Own, OwnHit, OwnFalse, OwnGSM, RefGSM string
}

// M14Cross is one arm against another.
type M14Cross struct {
	A, B, P50, P99, Max string
	OwnA, OwnB          string
	// AAtB is A's PAWS hit and false-hit rate at B's threshold.
	AAtB, BAtA         string
	Both, OnlyA, OnlyB int
	// SignP is the sign test on OnlyA against OnlyB, and AAtBFalse and
	// BAtAFalse the false-hit rates of AAtB and BAtA alone, to two decimals.
	SignP                string
	AAtBFalse, BAtAFalse string
	// NearPairs, NearMean and NearSD describe A minus B over the pairs B
	// scores near the thresholds.
	NearPairs, NearMean, NearSD string
}

// M14Trace is the recorded load.
type M14Trace struct {
	Rows               []M14TraceRow
	Hardware           string
	Meta               M14TraceMeta
	Rate, Repeat, Pool string
	HitShare           string
	// The arithmetic prediction for the mean beside what was measured, and
	// the differences between the two cache-off runs.
	PredictedMean, MeasuredMean, RepeatMean string
	P99Change, RepeatP99                    string
	BreakEven                               *M14BreakEven
}

// M14TraceMeta is the recording's meta.json.
type M14TraceMeta struct {
	Commit       string       `json:"commit"`
	Date         string       `json:"date"`
	Command      string       `json:"command"`
	Redis        string       `json:"redis"`
	FakeProvider FakeSettings `json:"fake_provider"`
}

// M14TraceRow is the time to first token of one group of requests.
type M14TraceRow struct {
	Run, Group, Requests string
	P50, P90, P99, Mean  string
	Errors               int
	// SendDelay is how late the generator sent the run's requests, p99.
	SendDelay string
	mean, p99 float64
	n         int
}

// M14BreakEven derives how slow a provider's first token must be before
// the semantic lookup pays for its embedding.
type M14BreakEven struct {
	Model string
	// Embed is Q1's added TTFT p50 of the semantic step, Hit the median
	// exact hit of the recording, both in ms.
	Embed, Hit string
	HitRate    string
	Rows       []M14BreakEvenRow
}

// M14BreakEvenRow is the break-even when Share of the traffic is a
// rewording of a stored prompt.
type M14BreakEvenRow struct{ Share, Seconds string }

func loadM14(resultsDir string, q1 *Q1) (*M14, error) {
	m := &M14{}
	var err error
	if m.Port, err = loadM14Port(filepath.Join(resultsDir, M14PortDir)); err != nil {
		return nil, err
	}
	if m.Trace, err = loadM14Trace(resultsDir, q1); err != nil {
		return nil, err
	}
	if m.Port == nil && m.Trace == nil {
		return nil, nil
	}
	m.Headline = m14Headline(m)
	return m, nil
}

func loadM14Port(dir string) (*M14Port, error) {
	p := &M14Port{}
	switch err := readJSON(filepath.Join(dir, cacheeval.SummaryFile), &p.S); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	p.Threshold = threshold(p.S.ReferenceThreshold)
	p.Hardware = describeHardware(p.S.Hardware)
	p.Date = day(p.S.Date)
	for _, a := range p.S.Arms {
		if len(a.AtReference) != len(p.S.Sets) || len(p.S.Sets) != 2 {
			return nil, fmt.Errorf("results: %s: arm %s does not cover the two pair sets", dir, a.Name)
		}
		p.Rows = append(p.Rows, m14Row(a))
		if a.Build != nil {
			p.Pairs = thousands(strconv.Itoa(all(a.Diffs).Pairs))
			p.MaxTokens = max(p.MaxTokens, a.Build.MaxTokens)
		}
	}
	for _, x := range p.S.Crosses {
		p.Crosses = append(p.Crosses, m14Cross(&p.S, x))
	}
	checks, err := m14Checks(&p.S)
	if err != nil {
		return nil, fmt.Errorf("results: %s: %w", dir, err)
	}
	p.Checks = checks
	fp32, int8 := p.S.Arm(cacheeval.ArmFP32), p.S.Arm(cacheeval.ArmINT8)
	p.OwnRatio = "n/a"
	if fp32.Own.Found && int8.Own.Found && fp32.Own.PerSet[0].HitRate.K > 0 {
		p.OwnRatio = fmt.Sprintf("%.0f%%", 100*float64(int8.Own.PerSet[0].HitRate.K)/float64(fp32.Own.PerSet[0].HitRate.K))
	}
	if sc := p.S.Showcase; sc.Arm != "" {
		a := p.S.Arm(sc.Arm)
		p.Showcase = fmt.Sprintf("`%s` (%s) at %s, serving %s of the PAWS paraphrases", sc.Arm, megabytes(a.Build.Bytes), threshold(sc.Threshold), rate(a.Own.PerSet[0].HitRate))
	}
	return p, nil
}

func megabytes(b int64) string { return fmt.Sprintf("%.1f MB", float64(b)/1e6) }

func cosDiff(v float64) string { return fmt.Sprintf("%+.6f", v) }
func cosAbs(v float64) string  { return fmt.Sprintf("%.6f", v) }

// all is the entry for every pair set together.
func all(d []cacheeval.PortDiff) cacheeval.PortDiff {
	for _, x := range d {
		if x.Set == cacheeval.AllSets {
			return x
		}
	}
	return cacheeval.PortDiff{}
}

func crossOf(s *cacheeval.PortSummary, a, b string) cacheeval.PortCross {
	for _, x := range s.Crosses {
		if x.A == a && x.B == b {
			return x
		}
	}
	return cacheeval.PortCross{}
}

func m14Row(a cacheeval.PortArm) M14Row {
	const none = "—"
	r := M14Row{Name: a.Name, File: none, Size: none, Runtime: "Ollama, Q3's run", Mean: none, SD: none, P50: none, P99: none, Max: none, Changed: none,
		RefHit: rate(a.AtReference[0].HitRate), RefFalse: rate(a.AtReference[0].FalseHitRate), RefGSM: rate(a.AtReference[1].HitRate),
		Own: "none", OwnHit: none, OwnFalse: none, OwnGSM: none}
	if b := a.Build; b != nil {
		r.File, r.Size, r.Runtime = b.File, megabytes(b.Bytes), b.Runtime
		if b.Quantization != "" {
			r.File += " (" + b.Quantization + ")"
		}
		if b.Graph == "disabled" {
			r.Runtime += ", graph rewrites off"
		}
		if b.Batch > 1 {
			r.Runtime += fmt.Sprintf(", %d texts per call", b.Batch)
		}
	}
	if len(a.Diffs) > 0 {
		d := all(a.Diffs)
		r.Mean, r.SD, r.P50, r.P99, r.Max = cosDiff(d.Mean), cosAbs(d.SD), cosAbs(d.AbsP50), cosAbs(d.AbsP99), cosAbs(d.AbsMax)
		n := 0
		for _, c := range a.ChangedSide {
			n += c
		}
		r.Changed = fmt.Sprintf("%d of %s", n, thousands(strconv.Itoa(d.Pairs)))
	}
	if a.Own.Found {
		r.Own = threshold(a.Own.Threshold)
		r.OwnHit, r.OwnFalse, r.OwnGSM = rate(a.Own.PerSet[0].HitRate), rate(a.Own.PerSet[0].FalseHitRate), rate(a.Own.PerSet[1].HitRate)
	}
	return r
}

func m14Cross(s *cacheeval.PortSummary, x cacheeval.PortCross) M14Cross {
	d := all(x.Diffs)
	at := func(p []cacheeval.SweepPoint) string {
		if len(p) == 0 {
			return "—"
		}
		return rate(p[0].HitRate) + " / " + rate(p[0].FalseHitRate)
	}
	own := func(name string) string {
		if a := s.Arm(name); a != nil && a.Own.Found {
			return threshold(a.Own.Threshold)
		}
		return "none"
	}
	falseHits := func(p []cacheeval.SweepPoint) string {
		if len(p) == 0 {
			return "—"
		}
		f := p[0].FalseHitRate
		return fmt.Sprintf("%.2f%% (%.2f–%.2f)", 100*f.P, 100*f.Low, 100*f.High)
	}
	return M14Cross{NearPairs: thousands(strconv.Itoa(x.Near.Pairs)), NearMean: cosDiff(x.Near.Mean), NearSD: cosAbs(x.Near.SD),
		SignP: strconv.FormatFloat(signTest(x.OnlyA, x.OnlyB), 'g', 2, 64), AAtBFalse: falseHits(x.AAtB), BAtAFalse: falseHits(x.BAtA), A: x.A, B: x.B, P50: cosAbs(d.AbsP50), P99: cosAbs(d.AbsP99), Max: cosAbs(d.AbsMax),
		OwnA: own(x.A), OwnB: own(x.B), AAtB: at(x.AAtB), BAtA: at(x.BAtA), Both: x.Both, OnlyA: x.OnlyA, OnlyB: x.OnlyB}
}

// m14Checks marks H14.1 to H14.5 by the bars PLAN.md fixed before the run.
func m14Checks(s *cacheeval.PortSummary) ([]M11Check, error) {
	arm := func(name string) (*cacheeval.PortArm, error) {
		a := s.Arm(name)
		if a == nil || len(a.AtReference) == 0 || !a.Own.Found {
			return nil, fmt.Errorf("arm %s is missing or has no threshold", name)
		}
		return a, nil
	}
	committed, err1 := arm(cacheeval.ArmCommitted)
	floor, err2 := arm(cacheeval.ArmOllamaBatch)
	fp32, err3 := arm(cacheeval.ArmFP32)
	int8, err4 := arm(cacheeval.ArmINT8)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return nil, err
	}
	noise, d32 := all(floor.Diffs), all(fp32.Diffs)
	q3 := committed.AtReference[0].HitRate
	at32, at8 := fp32.AtReference[0], int8.AtReference[0]
	own32, own8 := fp32.Own.PerSet[0].HitRate, int8.Own.PerSet[0].HitRate
	n8 := all(crossOf(s, cacheeval.ArmINT8Native, cacheeval.ArmINT8).Diffs)
	n32 := all(crossOf(s, cacheeval.ArmFP32Native, cacheeval.ArmFP32).Diffs)
	return []M11Check{
		{
			Hypothesis: "H14.1: Ollama against itself differs by at most 0.00001 at p99",
			Measured:   fmt.Sprintf("p99 %s, max %s over %s pairs", cosAbs(noise.AbsP99), cosAbs(noise.AbsMax), thousands(strconv.Itoa(noise.Pairs))),
			Held:       yesNo(noise.Pairs > 0 && noise.AbsP99 <= 0.00001),
		},
		{
			Hypothesis: "H14.2: fp32 differs from Ollama by under 0.0005 at p99, and at " + threshold(s.ReferenceThreshold) + " its PAWS false-hit rate is at most 1% with a hit rate inside Q3's interval",
			Measured: fmt.Sprintf("p99 %s; false hits %s; hits %s against Q3's %s", cosAbs(d32.AbsP99),
				rate(at32.FalseHitRate), rate(at32.HitRate), rate(q3)),
			Held: yesNo(d32.AbsP99 < 0.0005 && at32.FalseHitRate.P <= s.Target && at32.HitRate.P >= q3.Low && at32.HitRate.P <= q3.High),
		},
		{
			Hypothesis: "H14.3: int8 at " + threshold(s.ReferenceThreshold) + " keeps the false-hit bound and its PAWS hit rate falls under 1%",
			Measured:   fmt.Sprintf("false hits %s; hits %s", rate(at8.FalseHitRate), rate(at8.HitRate)),
			Held:       yesNo(at8.FalseHitRate.P <= s.Target && at8.HitRate.P < 0.01),
		},
		{
			Hypothesis: "H14.4: at its own threshold int8 serves under half of fp32's PAWS hit rate",
			Measured: fmt.Sprintf("%s at %s against %s at %s", rate(own8), threshold(int8.Own.Threshold),
				rate(own32), threshold(fp32.Own.Threshold)),
			Held: yesNo(2*own8.P < own32.P),
		},
		{
			Hypothesis: "H14.5: native and wasm differ by more than 0.001 at p99 on the int8 file and by under 0.0001 on fp32",
			Measured:   fmt.Sprintf("int8 p99 %s; fp32 p99 %s", cosAbs(n8.AbsP99), cosAbs(n32.AbsP99)),
			Held:       yesNo(n8.AbsP99 > 0.001 && n32.AbsP99 < 0.0001),
		},
	}, nil
}

func m14Headline(m *M14) string {
	var parts []string
	if m.Port != nil {
		fp32, int8 := m.Port.S.Arm(cacheeval.ArmFP32), m.Port.S.Arm(cacheeval.ArmINT8)
		parts = append(parts, fmt.Sprintf("Q3's threshold for MiniLM (%s) on other builds, PAWS hits: %s with fp32, %s with int8; each at its own threshold: %s at %s and %s at %s",
			m.Port.Threshold, pct1(fp32.AtReference[0].HitRate.P), pct1(int8.AtReference[0].HitRate.P),
			pct1(fp32.Own.PerSet[0].HitRate.P), threshold(fp32.Own.Threshold), pct1(int8.Own.PerSet[0].HitRate.P), threshold(int8.Own.Threshold)))
	}
	if m.Trace != nil {
		off, on := m.Trace.Rows[0], m.Trace.Rows[1]
		parts = append(parts, fmt.Sprintf("exact cache off → on at %s repeats: TTFT mean %s → %s ms, p99 %s → %s ms", m.Trace.Repeat, off.Mean, on.Mean, off.P99, on.P99))
	}
	return strings.Join(parts, "; ")
}

// m14TraceRuns are the recorded runs in the order they ran.
var m14TraceRuns = []string{"off", "on", "off-2"}

func loadM14Trace(resultsDir string, q1 *Q1) (*M14Trace, error) {
	dir := filepath.Join(resultsDir, M14TraceDir)
	t := &M14Trace{}
	switch err := readJSON(filepath.Join(dir, "meta.json"), &t.Meta); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	var runs [3]M14TraceRow
	var hits, misses M14TraceRow
	for i, name := range m14TraceRuns {
		var res bench.Result
		if err := readJSON(filepath.Join(dir, name+".json"), &res); err != nil {
			return nil, err
		}
		records, err := stalleval.ReadRecords(filepath.Join(dir, name+".jsonl.gz"))
		if err != nil {
			return nil, err
		}
		group := func(label string, keep func(bench.Record) bool) (M14TraceRow, error) {
			r := M14TraceRow{Run: name, Group: label, SendDelay: fmt.Sprintf("%.2f", res.SendDelay.P99)}
			var ttft []time.Duration
			for _, rec := range records {
				switch {
				case rec.Warmup || !keep(rec):
				case rec.Outcome != bench.OutcomeOK || rec.TTFTMS == nil:
					r.Errors++
				default:
					ttft = append(ttft, time.Duration(math.Round(*rec.TTFTMS*1e6)))
				}
			}
			if len(ttft) == 0 {
				return r, fmt.Errorf("results: %s: no request in group %q of run %s", dir, label, name)
			}
			st := bench.Summarise(ttft)
			r.n, r.mean, r.p99 = st.Count, st.Mean, st.P99
			r.Requests = thousands(strconv.Itoa(st.Count))
			r.P50, r.P90, r.P99, r.Mean = msf(st.P50), msf(st.P90), msf(st.P99), msf(st.Mean)
			return r, nil
		}
		if runs[i], err = group("all", func(bench.Record) bool { return true }); err != nil {
			return nil, err
		}
		if name == "on" {
			isHit := func(r bench.Record) bool { return r.Cache == "hit-exact" }
			if hits, err = group("hits", isHit); err != nil {
				return nil, err
			}
			if misses, err = group("misses", func(r bench.Record) bool { return !isHit(r) }); err != nil {
				return nil, err
			}
			t.Hardware = describeHardware(res.Hardware)
			t.Rate, t.Pool = num(res.Config.Rate), strconv.Itoa(res.Config.RepeatPool)
			t.Repeat = fmt.Sprintf("%.0f%%", 100*res.Config.Repeat)
		}
	}
	off, on, again := runs[0], runs[1], runs[2]
	t.Rows = []M14TraceRow{off, on, hits, misses, again}
	share := float64(hits.n) / float64(on.n)
	t.HitShare = pct1(share)
	t.PredictedMean = added(-share * (misses.mean - hits.mean))
	t.MeasuredMean, t.RepeatMean = added(on.mean-off.mean), added(again.mean-off.mean)
	t.P99Change, t.RepeatP99 = added(on.p99-off.p99), added(again.p99-off.p99)
	var err error
	t.BreakEven, err = m14BreakEven(filepath.Join(resultsDir, Q3Dir), q1, hits.P50)
	return t, err
}

// m14Shares are the shares of traffic that reword a stored prompt for
// which the break-even is printed.
var m14Shares = []float64{1, 0.3, 0.1}

// m14BreakEven is the first token T at which a semantic lookup costs
// nothing on average: it adds the embedding to every request and replaces
// T by a hit's own time on the share h·r of them, so T = hit + E / (h·r).
// Nil if Q1's embedding step or Q3's sweep has not been measured.
func m14BreakEven(q3Dir string, q1 *Q1, hitP50 string) (*M14BreakEven, error) {
	if q1 == nil || q1.Breakdown == nil || q1.Breakdown.EmbedStep() == nil {
		return nil, nil
	}
	e := q1.Breakdown.EmbedStep().TTFTP50
	var s cacheeval.Summary
	switch err := readJSON(filepath.Join(q3Dir, cacheeval.SummaryFile), &s); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	hit, err := strconv.ParseFloat(hitP50, 64)
	if err != nil {
		return nil, fmt.Errorf("results: %w", err)
	}
	for _, j := range s.Joints {
		if !j.Found || !j.Guard || j.Model != s.Chosen.Model || j.PerSet[0].HitRate.K == 0 || !e.ok || e.v <= 0 {
			continue
		}
		h := j.PerSet[0].HitRate
		b := &M14BreakEven{Model: j.Model, Embed: msf(e.v), Hit: hitP50, HitRate: rate(h)}
		for _, r := range m14Shares {
			b.Rows = append(b.Rows, M14BreakEvenRow{Share: fmt.Sprintf("%.0f%%", 100*r), Seconds: fmt.Sprintf("%.1f", (hit+e.v/(h.P*r))/1000)})
		}
		return b, nil
	}
	return nil, nil
}
