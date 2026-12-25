// Package sitedata generates the showcase page's data (site/) from the
// committed result files, so that no measured number on the page is typed.
// Two figures are quoted from a paper; they are marked as quoted here and
// on the page.
package sitedata

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/TheAsianFish/switchboard/internal/bench"
	"github.com/TheAsianFish/switchboard/internal/cacheeval"
	"github.com/TheAsianFish/switchboard/internal/demo"
	"github.com/TheAsianFish/switchboard/internal/results"
	"github.com/TheAsianFish/switchboard/internal/router"
	"github.com/TheAsianFish/switchboard/internal/routereval"
	"github.com/TheAsianFish/switchboard/internal/stalleval"
)

// Source says where a panel's numbers were measured.
type Source struct {
	Commit   string `json:"commit"`
	Date     string `json:"date"`
	Command  string `json:"command"`
	Hardware string `json:"hardware"`
	// Path is the raw files' directory in the repository.
	Path string `json:"path"`
}

func source(commit, date, command, path string, h bench.Hardware) Source {
	return Source{
		Commit: commit, Date: date[:min(len(date), len("2006-01-02"))], Command: command, Path: path,
		Hardware: fmt.Sprintf("%s, %d logical CPUs", h.CPUModel, h.NumCPU),
	}
}

// Cache is cache.json: the preloaded pairs and the measured rates behind
// the threshold slider.
type Cache struct {
	Source Source              `json:"source"`
	Build  cacheeval.PortBuild `json:"build"`
	// Threshold is the one calibrated on this build, and Guess the one the
	// page opens at.
	Threshold float64 `json:"threshold"`
	Guess     float64 `json:"guess"`
	// First is the pair the page opens with.
	First string                     `json:"first"`
	Rule  string                     `json:"rule"`
	Pairs []cacheeval.PortVectorPair `json:"pairs"`
	// Thresholds is the slider's grid; the rates are indexed like it.
	Thresholds []float64 `json:"thresholds"`
	Sets       []SetRate `json:"sets"`
	// Shipped is the gateway's default, a different embedder.
	Shipped Shipped `json:"shipped"`
	Quoted  Quoted  `json:"quoted"`
}

// SetRate is one pair set's rates over the grid, with the number guard and
// without it.
type SetRate struct {
	Set       string `json:"set"`
	Positives int    `json:"positives"`
	Negatives int    `json:"negatives"`
	Guarded   Rates  `json:"guarded"`
	Unguarded Rates  `json:"unguarded"`
}

// Rates are [count, rate, low, high] per threshold, the interval Wilson's
// at 95%.
type Rates struct {
	Hit      [][4]float64 `json:"hit"`
	FalseHit [][4]float64 `json:"false_hit"`
}

// Shipped is Q3's operating point.
type Shipped struct {
	Model     string         `json:"model"`
	Threshold float64        `json:"threshold"`
	Set       string         `json:"set"`
	Hit       cacheeval.Rate `json:"hit"`
	FalseHit  cacheeval.Rate `json:"false_hit"`
}

// Quoted is a figure from someone else's paper, under their protocol.
type Quoted struct {
	Precision float64 `json:"precision"`
	Threshold float64 `json:"threshold"`
	Cite      string  `json:"cite"`
	URL       string  `json:"url"`
	Read      string  `json:"read"`
}

// meanCache is RESULTS.md's "Outside reference points" entry for Q3.
var meanCache = Quoted{
	Precision: 0.52, Threshold: 0.7,
	Cite: "Gill et al., MeanCache, Table 1 (v3)", URL: "https://arxiv.org/abs/2403.02694", Read: "2026-11-24",
}

const (
	guess     = 0.95
	firstPair = "paws-2"
)

func buildCache(resultsDir string) (*Cache, error) {
	dir := filepath.Join(resultsDir, results.M14PortDir)
	var sum cacheeval.PortSummary
	if err := readJSON(filepath.Join(dir, cacheeval.SummaryFile), &sum); err != nil {
		return nil, err
	}
	arm := sum.Arm(sum.Showcase.Arm)
	var vec cacheeval.PortVectors
	if err := readJSON(filepath.Join(dir, "vectors-"+sum.Showcase.Arm+".json"), &vec); err != nil {
		return nil, err
	}
	if arm == nil || vec.Build == nil {
		return nil, fmt.Errorf("sitedata: %s: no arm %q with a build", dir, sum.Showcase.Arm)
	}
	c := &Cache{
		Source: source(sum.Commit, sum.Date, "make eval-cache-port", "eval/results/"+results.M14PortDir, sum.Hardware),
		Build:  *vec.Build, Threshold: sum.Showcase.Threshold, Guess: guess, First: firstPair,
		Rule: vec.Rule, Pairs: vec.Pairs, Thresholds: cacheeval.PortThresholds(), Quoted: meanCache,
	}
	at := slices.Index(c.Thresholds, c.Threshold)
	if at < 0 || !slices.Contains(c.Thresholds, c.Guess) {
		return nil, fmt.Errorf("sitedata: threshold %v or %v is not on the grid", c.Threshold, c.Guess)
	}
	for i, set := range sum.Sets {
		var sims cacheeval.Sims
		if err := readJSON(filepath.Join(dir, "sims-"+sum.Showcase.Arm+"-"+set+".json"), &sims); err != nil {
			return nil, err
		}
		r := SetRate{Set: set}
		for _, t := range c.Thresholds {
			on, off := cacheeval.PointAt(sims.Pairs, t, true), cacheeval.PointAt(sims.Pairs, t, false)
			r.Guarded.add(on)
			r.Unguarded.add(off)
			r.Positives, r.Negatives = on.HitRate.N, on.FalseHitRate.N
			if t == c.Threshold && on != arm.Own.PerSet[i] {
				return nil, fmt.Errorf("sitedata: %s at %v: %+v, but summary.json says %+v", set, t, on, arm.Own.PerSet[i])
			}
		}
		c.Sets = append(c.Sets, r)
	}
	var q3 cacheeval.Summary
	if err := readJSON(filepath.Join(resultsDir, results.Q3Dir, cacheeval.SummaryFile), &q3); err != nil {
		return nil, err
	}
	for _, j := range q3.Joints {
		if j.Model == q3.Chosen.Model && j.Guard == q3.Chosen.Guard && j.Found {
			c.Shipped = Shipped{Model: j.Model, Threshold: j.Threshold, Set: q3.Sets[0], Hit: j.PerSet[0].HitRate, FalseHit: j.PerSet[0].FalseHitRate}
		}
	}
	if c.Shipped.Model == "" {
		return nil, errors.New("sitedata: Q3 chose no model")
	}
	return c, nil
}

func (r *Rates) add(p cacheeval.SweepPoint) {
	row := func(x cacheeval.Rate) [4]float64 { return [4]float64{float64(x.K), x.P, x.Low, x.High} }
	r.Hit = append(r.Hit, row(p.HitRate))
	r.FalseHit = append(r.FalseHit, row(p.FalseHitRate))
}

// Router is router.json: eval questions with their embeddings and recorded
// answers, and the held-out frontier behind the target slider.
type Router struct {
	Source    Source   `json:"source"`
	Embedding string   `json:"embedding"`
	CostUnit  string   `json:"cost_unit"`
	Models    []string `json:"models"`
	Best      string   `json:"best"`
	// Target is the shipped quality target.
	Target float64 `json:"target"`
	// Total is the size of the eval set the questions were taken from, one
	// in Every. The shipped weights were trained on all of it.
	Total     int              `json:"total"`
	Every     int              `json:"every"`
	Questions []RouterQuestion `json:"questions"`
	// Frontier is the cross-validated result per target.
	Frontier []Frontier `json:"frontier"`
	// BestAccuracy and BestCost are always asking Best.
	BestAccuracy float64 `json:"best_accuracy"`
	BestCost     float64 `json:"best_cost"`
	// Gain is the operating point's accuracy over a random mix of the
	// cheapest and best model at the same cost.
	Gain   float64    `json:"gain"`
	GainCI [2]float64 `json:"gain_ci"`
}

// RouterQuestion is one eval question as the router sees it.
type RouterQuestion struct {
	ID      string `json:"id"`
	Dataset string `json:"dataset"`
	Subject string `json:"subject,omitempty"`
	demo.Prompt
	Answer  string         `json:"answer"`
	Replies []RoutedAnswer `json:"replies"`
}

// RoutedAnswer is a candidate's recorded reply, in Router.Models order.
type RoutedAnswer struct {
	Extracted string  `json:"extracted"`
	Correct   bool    `json:"correct"`
	Cost      float64 `json:"cost"`
}

// Frontier is the held-out result at one target.
type Frontier struct {
	Target     float64            `json:"target"`
	Accuracy   float64            `json:"accuracy"`
	AccuracyCI [2]float64         `json:"accuracy_ci"`
	Cost       float64            `json:"cost"`
	Line       float64            `json:"line"`
	Share      map[string]float64 `json:"share"`
}

// questionStep takes every 25th question, 24 of 600, whatever its result.
const questionStep = 25

func buildRouter(root, resultsDir string) (*Router, error) {
	dir := filepath.Join(resultsDir, routereval.ResultsDir)
	var sum routereval.Summary
	var meta routereval.Meta
	if err := errors.Join(readJSON(filepath.Join(dir, "summary.json"), &sum), readJSON(filepath.Join(dir, "meta.json"), &meta)); err != nil {
		return nil, err
	}
	w, err := router.Default()
	if err != nil {
		return nil, err
	}
	r := &Router{
		Source:    source(meta.Commit, meta.Date, meta.Command, "eval/results/"+routereval.ResultsDir, meta.Hardware),
		Embedding: meta.Embedding, CostUnit: sum.CostUnit, Best: sum.Best, Target: w.QualityTarget,
		Total: sum.Questions, Every: questionStep, Gain: sum.OperatingPoint.Gain, GainCI: sum.OperatingPoint.GainCI,
	}
	for _, c := range w.Candidates {
		r.Models = append(r.Models, c.Model)
	}
	for _, c := range sum.Candidates {
		if c.Model == sum.Best {
			r.BestAccuracy, r.BestCost = c.Accuracy, c.CostPer1K
		}
	}
	set, err := routereval.LoadSet(filepath.Join(root, "eval/router/data/questions.jsonl"),
		filepath.Join(root, "eval/recordings/router"), meta.Embedding, r.Models, meta.Params)
	if err != nil {
		return nil, err
	}
	labels := map[string]map[string]routereval.Label{}
	for m, ls := range set.Labels {
		labels[m] = map[string]routereval.Label{}
		for _, l := range ls {
			labels[m][l.ID] = l
		}
	}
	for i := 0; i < len(set.Table.Questions); i += questionStep {
		q := set.Table.Questions[i]
		_, text := routereval.Prompt(q)
		rq := RouterQuestion{ID: q.ID, Dataset: q.Dataset, Subject: q.Subject, Answer: q.Answer,
			Prompt: demo.Prompt{Text: text, Vector: set.Table.Embedding[i]}}
		for m, model := range r.Models {
			rq.Replies = append(rq.Replies, RoutedAnswer{
				Extracted: labels[model][q.ID].Extracted, Correct: set.Table.Correct[i][m], Cost: set.Table.Cost[i][m],
			})
		}
		r.Questions = append(r.Questions, rq)
	}
	for _, v := range sum.Variants {
		if v.Name != sum.OperatingPoint.Variant {
			continue
		}
		for _, p := range v.Frontier {
			r.Frontier = append(r.Frontier, Frontier{Target: p.Target, Accuracy: p.Accuracy, AccuracyCI: p.AccuracyCI, Cost: p.CostPer1K, Line: p.LineAccuracy, Share: p.Share})
		}
	}
	return r, nil
}

// Trace is trace.json: the recorded load with the exact cache off and on.
type Trace struct {
	Source   Source  `json:"source"`
	Rate     float64 `json:"rate"`
	Seconds  float64 `json:"seconds"`
	Repeat   float64 `json:"repeat"`
	Provider string  `json:"provider_first_token"`
	Off      Run     `json:"off"`
	On       Run     `json:"on"`
	// Again repeats Off: what two identical runs differ by.
	Again bench.Stats `json:"again"`
}

// Run is one recorded run.
type Run struct {
	Stats bench.Stats `json:"stats"`
	Hits  int         `json:"hits"`
	// TTFT is base64 of little-endian uint16: each request's time to first
	// token in microseconds, in schedule order. The top bit marks a hit.
	TTFT string `json:"ttft"`
}

const hitBit = 1 << 15

func buildTrace(resultsDir string) (*Trace, error) {
	dir := filepath.Join(resultsDir, results.M14TraceDir)
	var meta results.M14TraceMeta
	if err := readJSON(filepath.Join(dir, "meta.json"), &meta); err != nil {
		return nil, err
	}
	t := &Trace{Provider: meta.FakeProvider.Latency}
	for _, run := range []struct {
		name string
		to   *Run
	}{{"off", &t.Off}, {"on", &t.On}} {
		var res bench.Result
		if err := readJSON(filepath.Join(dir, run.name+".json"), &res); err != nil {
			return nil, err
		}
		records, err := stalleval.ReadRecords(filepath.Join(dir, run.name+".jsonl.gz"))
		if err != nil {
			return nil, err
		}
		var raw []byte
		for _, rec := range records {
			if rec.Warmup {
				continue
			}
			if rec.TTFTMS == nil || rec.Outcome != bench.OutcomeOK {
				return nil, fmt.Errorf("sitedata: %s: request %d has no first token", run.name, rec.I)
			}
			us := math.Round(*rec.TTFTMS * 1000)
			if us >= hitBit {
				return nil, fmt.Errorf("sitedata: %s: request %d took %v us, over the format's %d", run.name, rec.I, us, hitBit-1)
			}
			v := uint16(us)
			if rec.Cache == "hit-exact" {
				v |= hitBit
				run.to.Hits++
			}
			raw = binary.LittleEndian.AppendUint16(raw, v)
		}
		if len(raw)/2 != res.TTFT.Count {
			return nil, fmt.Errorf("sitedata: %s: %d records, but the run counted %d", run.name, len(raw)/2, res.TTFT.Count)
		}
		run.to.Stats, run.to.TTFT = res.TTFT, base64.StdEncoding.EncodeToString(raw)
		t.Source = source(meta.Commit, meta.Date, "make bench-cache-trace", "eval/results/"+results.M14TraceDir, res.Hardware)
		t.Rate, t.Seconds, t.Repeat = res.Config.Rate, res.Config.DurationSec, res.Config.Repeat
	}
	var again bench.Result
	if err := readJSON(filepath.Join(dir, "off-2.json"), &again); err != nil {
		return nil, err
	}
	t.Again = again.TTFT
	return t, nil
}

// Overhead is overhead.json: what each gateway adds to a direct call.
type Overhead struct {
	Source  Source        `json:"source"`
	LiteLLM string        `json:"litellm"`
	Rate    string        `json:"rate"`
	High    string        `json:"high_rate"`
	Arms    []OverheadArm `json:"arms"`
}

// OverheadArm is one gateway, as RESULTS.md's Q1 prints it.
type OverheadArm struct {
	Name string `json:"name"`
	// P50 and P99 are the added milliseconds with 95% intervals, and Added
	// the p50 alone.
	Added string `json:"added"`
	P50   string `json:"p50"`
	P99   string `json:"p99"`
	CPU   string `json:"cpu_ms"`
	// AtHigh is the share of the schedule completed at the higher rate;
	// Saturated says why no overhead is given there, if so.
	AtHigh    string `json:"at_high"`
	Saturated string `json:"saturated,omitempty"`
	HighP50   string `json:"high_p50,omitempty"`
}

const (
	overheadRate = 50
	overheadHigh = 200
)

func buildOverhead(resultsDir string) (*Overhead, error) {
	m, err := results.LoadM15(resultsDir)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("sitedata: no outside comparison; run make bench-outside")
	}
	o := &Overhead{
		Source:  source(m.Meta.Commit, m.Meta.Date, "make bench-outside", "eval/results/"+results.M15Dir, bench.Hardware{}),
		LiteLLM: m.Meta.LiteLLM.Version, Rate: fmt.Sprint(overheadRate), High: fmt.Sprint(overheadHigh),
	}
	o.Source.Hardware = m.Hardware
	for _, a := range []struct{ arm, name string }{{"switchboard", "Switchboard"}, {"litellm-1", "LiteLLM proxy, one worker"}} {
		low, err := m.Cell(a.arm, false, overheadRate)
		if err != nil {
			return nil, fmt.Errorf("sitedata: %w", err)
		}
		high, err := m.Cell(a.arm, false, overheadHigh)
		if err != nil {
			return nil, fmt.Errorf("sitedata: %w", err)
		}
		if low.Saturated != "" {
			return nil, fmt.Errorf("sitedata: %s is saturated at %v requests per second", a.arm, overheadRate)
		}
		arm := OverheadArm{Name: a.name, Added: low.Added50.Point(), P50: low.Added50.String(), P99: low.Added99.String(), CPU: low.CPUPerRequest, AtHigh: high.Completed, Saturated: high.Saturated}
		if high.Saturated == "" {
			arm.HighP50 = high.Added50.String()
		}
		o.Arms = append(o.Arms, arm)
	}
	return o, nil
}

// Parity is what native Go answers to the page's own questions; the site's
// tests ask the WebAssembly build the same ones.
type Parity struct {
	Lookups []ParityLookup `json:"lookups"`
	Routes  []ParityRoute  `json:"routes"`
}

// ParityLookup is one preloaded pair at one setting.
type ParityLookup struct {
	Pair         string           `json:"pair"`
	Threshold    float64          `json:"threshold"`
	MatchNumbers bool             `json:"match_numbers"`
	Result       demo.CacheResult `json:"result"`
}

// ParityRoute is one question's choice at every target of the frontier.
type ParityRoute struct {
	Question string    `json:"question"`
	Targets  []float64 `json:"targets"`
	Models   []string  `json:"models"`
	Probs    []float64 `json:"probs"`
}

func buildParity(ctx context.Context, c *Cache, r *Router) (*Parity, error) {
	p := &Parity{}
	for _, pair := range c.Pairs {
		var a, b demo.Vector
		if err := errors.Join(json.Unmarshal([]byte(`"`+pair.VectorA+`"`), &a), json.Unmarshal([]byte(`"`+pair.VectorB+`"`), &b)); err != nil {
			return nil, err
		}
		for _, t := range []float64{c.Guess, 0.99, c.Threshold} {
			for _, guard := range []bool{true, false} {
				res, err := demo.Lookup(ctx, demo.CacheRequest{Stored: []demo.Prompt{{Text: pair.A, Vector: a}}, Sent: demo.Prompt{Text: pair.B, Vector: b}, Threshold: t, MatchNumbers: guard})
				if err != nil {
					return nil, err
				}
				p.Lookups = append(p.Lookups, ParityLookup{Pair: pair.ID, Threshold: t, MatchNumbers: guard, Result: res})
			}
		}
	}
	for _, q := range r.Questions {
		row := ParityRoute{Question: q.ID}
		for _, f := range r.Frontier {
			res, err := demo.Route(ctx, demo.RouteRequest{Prompt: q.Prompt, Target: f.Target})
			if err != nil {
				return nil, err
			}
			row.Targets, row.Models, row.Probs = append(row.Targets, f.Target), append(row.Models, res.Model), res.Probs
		}
		p.Routes = append(p.Routes, row)
	}
	return p, nil
}

// Paths of the generated files under the repository root.
const (
	DataDir    = "site/public/data"
	ParityPath = "site/tests/parity.json"
)

// Build renders every generated file, keyed by its path under root.
func Build(ctx context.Context, root string) (map[string][]byte, error) {
	dir := filepath.Join(root, "eval/results")
	c, err := buildCache(dir)
	if err != nil {
		return nil, err
	}
	r, err := buildRouter(root, dir)
	if err != nil {
		return nil, err
	}
	t, err := buildTrace(dir)
	if err != nil {
		return nil, err
	}
	o, err := buildOverhead(dir)
	if err != nil {
		return nil, err
	}
	p, err := buildParity(ctx, c, r)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for path, v := range map[string]any{
		DataDir + "/cache.json": c, DataDir + "/router.json": r, DataDir + "/trace.json": t, DataDir + "/overhead.json": o,
		ParityPath: p,
	} {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("sitedata: %s: %w", path, err)
		}
		out[path] = append(b, '\n')
	}
	return out, nil
}

// Main implements `switchboard eval site-data`.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("eval site-data", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repository root")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	files, err := Build(ctx, *root)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	for path, b := range files {
		full := filepath.Join(*root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(full), 0o755), os.WriteFile(full, b, 0o644)); err != nil {
			_, _ = fmt.Fprintf(stderr, "sitedata: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "wrote %s (%d bytes)\n", path, len(b))
	}
	return 0
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("sitedata: %w", err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("sitedata: %s: %w", path, err)
	}
	return nil
}
