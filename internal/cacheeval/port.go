package cacheeval

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/TheAsianFish/switchboard/internal/bench"
	"github.com/TheAsianFish/switchboard/internal/embed"
)

// portFineFrom is where the port sweep's fine steps start. int8's cosines
// sit lower than fp32's, and Q3's grid is 25 times coarser under 0.99,
// which would hand int8 a worse threshold for a reason that is the
// grid's and not the build's.
const portFineFrom = 0.95

// portNearFrom bounds PortCross.Near. An error's spread over every pair says
// little about the pairs a threshold separates, which all score near 1.
const portNearFrom = 0.99

// modelMaxTokens is the longest input all-MiniLM-L6-v2 takes; a longer
// text would be cut without an error.
const modelMaxTokens = 512

// portArm is one arm: a build of the model in a runtime.
type portArm struct {
	name string
	// build, runtime and graph are embed.mjs's arguments; build is empty
	// for the Ollama arms.
	build, runtime, graph string
	batch                 int
}

// Arm names the analysis refers to.
const (
	ArmCommitted   = "q3-committed"
	ArmOllamaBatch = "ollama-batch"
	ArmOllama      = "ollama"
	ArmFP32        = "fp32-wasm"
	ArmFP16        = "fp16-wasm"
	ArmINT8        = "int8-wasm"
	ArmFP32Native  = "fp32-native"
	ArmINT8Native  = "int8-native"
	ArmINT8NoGraph = "int8-wasm-nograph"
)

// portArms are the arms in the order they are reported.
var portArms = []portArm{
	// Q3's own recipe, 64 texts per call: the noise floor.
	{name: ArmOllamaBatch, batch: 64},
	// One text per call, as the gateway and every arm below embed.
	{name: ArmOllama, batch: 1},
	{name: ArmFP32, build: "fp32", runtime: "wasm", graph: "all", batch: 1},
	{name: ArmFP16, build: "fp16", runtime: "wasm", graph: "all", batch: 1},
	{name: ArmINT8, build: "int8", runtime: "wasm", graph: "all", batch: 1},
	{name: ArmFP32Native, build: "fp32", runtime: "native", graph: "all", batch: 1},
	{name: ArmINT8Native, build: "int8", runtime: "native", graph: "all", batch: 1},
	// The control for the runtime comparison: the same file in the same
	// wasm runtime, with its graph rewrites off.
	{name: ArmINT8NoGraph, build: "int8", runtime: "wasm", graph: "disabled", batch: 1},
}

// portCrosses are the pairs of arms compared with each other.
var portCrosses = [][2]string{
	{ArmFP32Native, ArmFP32},
	{ArmINT8Native, ArmINT8},
	{ArmINT8NoGraph, ArmINT8},
	{ArmINT8, ArmFP32},
}

// vectorArms are the arms whose vectors are kept for the browser page.
var vectorArms = []string{ArmFP32, ArmFP16, ArmINT8}

// ShowcaseRule is PLAN.md's rule for the page's embedder, fixed before
// the run.
const ShowcaseRule = "The smallest export whose PAWS hit rate at its own threshold, in wasm, is inside fp32's 95% interval, at that export's threshold; if only fp32 qualifies, int8 at its own wasm threshold, with the hit rate it gives up shown."

type portConfig struct {
	data, out, ref, refModel, ollama, script, models string
	target                                           float64
	fromSims                                         bool
	limit, jobs                                      int
}

// portMain asks whether the threshold Q3 calibrated on Ollama's
// all-minilm survives another build of the same weights:
// `switchboard eval cache-port`.
//
// Every arm embeds the Q3 pair sets and writes one sims-<arm>-<set>.json
// per set, each pair with its difference from the committed Q3 cosine.
// summary.json is a function of those files and Q3's; --from-sims
// recomputes it without embedding anything.
func portMain(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("cache-port", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var c portConfig
	flags.StringVar(&c.data, "data", "eval/cache/data", "directory of the committed pair sets")
	flags.StringVar(&c.out, "out", "eval/results/m14-cache-port", "directory for the raw similarity files and summary.json")
	flags.StringVar(&c.ref, "ref", "eval/results/q3-cache", "directory of the committed Q3 run")
	flags.StringVar(&c.refModel, "ref-model", "all-minilm", "the Q3 model the arms are builds of")
	flags.StringVar(&c.ollama, "ollama", envOr("OLLAMA_URL", "http://localhost:11434"), "Ollama base URL")
	flags.StringVar(&c.script, "script", "eval/cacheport/embed.mjs", "the Node embedder")
	flags.StringVar(&c.models, "models", "eval/cacheport/models", "directory fetch.mjs downloaded the ONNX files to")
	flags.Float64Var(&c.target, "target", 0.01, "false-hit rate the threshold must meet")
	flags.BoolVar(&c.fromSims, "from-sims", false, "embed nothing and recompute summary.json from the sims files in --out")
	flags.IntVar(&c.limit, "limit", 0, "pairs per set, 0 for all (for smoke runs)")
	flags.IntVar(&c.jobs, "jobs", 4, "ONNX arms to run at once, each on one thread")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if c.limit < 0 || c.jobs < 1 || c.target <= 0 || c.target >= 1 {
		return errors.New("--limit must not be negative, --jobs positive, --target in (0, 1)")
	}
	sets := []string{SetPAWS, SetGSM}
	ref, err := loadSims(c.ref, []string{c.refModel}, sets)
	if err != nil {
		return err
	}
	var q3 Summary
	if err := readJSONFile(filepath.Join(c.ref, SummaryFile), &q3); err != nil {
		return err
	}
	threshold, err := referenceThreshold(q3, c.refModel)
	if err != nil {
		return err
	}

	var sims []Sims
	if c.fromSims {
		names := make([]string, len(portArms))
		for i, a := range portArms {
			names[i] = a.name
		}
		if sims, err = loadSims(c.out, names, sets); err != nil {
			return err
		}
	} else {
		info := RunInfo{
			Commit:   gitCommit(ctx),
			Date:     time.Now().UTC().Format(time.RFC3339),
			Command:  commandLine("cache-port", args),
			Hardware: bench.DetectHardware(),
		}
		if sims, err = portEmbedAll(ctx, c, sets, ref, info, stdout); err != nil {
			return err
		}
	}
	s, err := PortSummarise(sims, ref, sets, threshold, c.target)
	if err != nil {
		return err
	}
	path := filepath.Join(c.out, SummaryFile)
	if err := writeJSON(path, s); err != nil {
		return err
	}
	printPort(stdout, s)
	_, _ = fmt.Fprintf(stdout, "wrote %s\n", path)
	return nil
}

// referenceThreshold is the threshold Q3's rule picked for model, with
// the number guard.
func referenceThreshold(q3 Summary, model string) (float64, error) {
	for _, j := range q3.Joints {
		if j.Model == model && j.Guard && j.Found {
			return j.Threshold, nil
		}
	}
	return 0, fmt.Errorf("cache-port: the Q3 summary has no guarded threshold for %s", model)
}

// portEmbedAll runs every arm: Ollama's one after the other, because
// Ollama uses every core, then the ONNX arms c.jobs at a time.
func portEmbedAll(ctx context.Context, c portConfig, sets []string, ref []Sims, info RunInfo, stdout io.Writer) ([]Sims, error) {
	pairs, _, err := buildPairs(c.data, c.limit)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(c.out, 0o755); err != nil {
		return nil, fmt.Errorf("cache-port: %w", err)
	}
	selected := selectPairs(pairs, ref, sets)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	out := make([][]Sims, len(portArms))
	errs := make([]error, len(portArms))
	var mu sync.Mutex // guards stdout
	run := func(i int) {
		a := portArms[i]
		if out[i], errs[i] = runPortArm(ctx, c, a, sets, pairs, selected, ref, info); errs[i] != nil {
			cancel()
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, s := range out[i] {
			_, _ = fmt.Fprintf(stdout, "%s %s: %d pairs, %d texts, %.1f s\n", a.name, s.Set, len(s.Pairs), s.Texts, s.EmbedSeconds)
		}
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, c.jobs)
	for i, a := range portArms {
		if a.build == "" {
			run(i)
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			run(i)
		})
	}
	wg.Wait()
	// The first real failure cancels the rest, so report that one and not
	// a cancellation it caused.
	var failed error
	for i, err := range errs {
		if err != nil && (failed == nil || errors.Is(failed, context.Canceled)) {
			failed = fmt.Errorf("cache-port: arm %s: %w", portArms[i].name, err)
		}
	}
	if failed != nil {
		return nil, failed
	}
	return slices.Concat(out...), nil
}

// runPortArm embeds every set with one arm and writes its files.
func runPortArm(ctx context.Context, c portConfig, a portArm, sets []string, pairs map[string][]Pair, selected map[string]bool, ref []Sims, info RunInfo) ([]Sims, error) {
	var e embed.Embedder
	var build *PortBuild
	finish := func() error { return nil }
	if a.build == "" {
		b, err := ollamaBuild(ctx, c.ollama, c.refModel)
		if err != nil {
			return nil, err
		}
		e, build = &embed.Ollama{BaseURL: c.ollama, Name: c.refModel, Timeout: 2 * time.Minute}, b
	} else {
		n, err := startNode(ctx, a.name, "node", c.script, c.models, a.build, a.runtime, a.graph)
		if err != nil {
			return nil, err
		}
		defer func() { _ = n.Close() }()
		e, build, finish = n, &n.build, n.Close
	}
	build.Batch = a.batch

	v := PortVectors{RunInfo: info, Arm: a.name, Build: build, Rule: selectRule}
	var out []Sims
	for _, set := range sets {
		s, vecs, err := embedSetVectors(ctx, e, set, pairs[set], a.batch)
		if err != nil {
			return nil, err
		}
		s.Model, s.RunInfo, s.Build = a.name, info, build
		if err := setDiffs(&s, ref); err != nil {
			return nil, err
		}
		for i, p := range pairs[set] {
			if selected[p.ID] {
				v.Pairs = append(v.Pairs, PortVectorPair{Set: set, Pair: p, Cos: s.Pairs[i].Cos, VectorA: encodeVector(vecs[p.A]), VectorB: encodeVector(vecs[p.B])})
			}
		}
		out = append(out, s)
	}
	if err := finish(); err != nil {
		return nil, err
	}
	if build.MaxTokens > modelMaxTokens {
		return nil, fmt.Errorf("a text has %d tokens and the model takes %d, so it was cut", build.MaxTokens, modelMaxTokens)
	}
	// Written last, so that every file carries the arm's token maximum.
	for _, s := range out {
		if err := writeSims(filepath.Join(c.out, simsFileName(a.name, s.Set)), s); err != nil {
			return nil, err
		}
	}
	if slices.Contains(vectorArms, a.name) {
		if err := writeJSON(filepath.Join(c.out, "vectors-"+a.name+".json"), v); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// setDiffs fills each pair's difference from the reference run.
func setDiffs(s *Sims, ref []Sims) error {
	r, err := simsOf(ref, "", s.Set)
	if err != nil {
		return err
	}
	if len(s.Pairs) > len(r.Pairs) {
		return fmt.Errorf("%s has %d pairs and the reference %d", s.Set, len(s.Pairs), len(r.Pairs))
	}
	for i := range s.Pairs {
		if s.Pairs[i].ID != r.Pairs[i].ID {
			return fmt.Errorf("%s pair %d is %s and the reference's is %s", s.Set, i, s.Pairs[i].ID, r.Pairs[i].ID)
		}
		d := round6(s.Pairs[i].Cos - r.Pairs[i].Cos)
		s.Pairs[i].Diff = &d
	}
	return nil
}

// simsOf finds the similarities of a model ("" for any) on a set.
func simsOf(sims []Sims, model, set string) (*Sims, error) {
	for i := range sims {
		if (model == "" || sims[i].Model == model) && sims[i].Set == set {
			return &sims[i], nil
		}
	}
	return nil, fmt.Errorf("cache-port: no similarities for %q on %s", model, set)
}

// selectPerKind is how many pairs of each kind and set keep vectors.
const selectPerKind = 8

// selectAbove is the cosine a selected pair has in the committed Q3 run:
// a guessed threshold of 0.95 serves all of them.
const selectAbove = 0.95

const selectRule = "In file order, the first 8 positives and the first 8 negatives of each pair set whose committed Q3 cosine is at least 0.95 and whose two texts differ."

// selectPairs applies selectRule. The choice reads only the committed Q3
// cosines, so every build keeps the same pairs.
func selectPairs(pairs map[string][]Pair, ref []Sims, sets []string) map[string]bool {
	out := map[string]bool{}
	for _, set := range sets {
		r, err := simsOf(ref, "", set)
		if err != nil {
			continue
		}
		kept := map[bool]int{}
		for i, p := range pairs[set] {
			if i < len(r.Pairs) && r.Pairs[i].Cos >= selectAbove && !r.Pairs[i].Exact && kept[p.Same] < selectPerKind {
				kept[p.Same]++
				out[p.ID] = true
			}
		}
	}
	return out
}

// PortSummarise computes the summary from the arms' similarities and the
// reference run's. The result depends only on its arguments.
func PortSummarise(sims, ref []Sims, sets []string, threshold, target float64) (PortSummary, error) {
	if len(sims) == 0 || len(ref) == 0 {
		return PortSummary{}, errors.New("cache-port: no similarities")
	}
	s := PortSummary{
		RunInfo: sims[0].RunInfo, Target: target, Step: thresholdStep, FineFrom: portFineFrom, FineStep: fineStep,
		ReferenceModel: ref[0].Model, ReferenceCommit: ref[0].Commit, ReferenceDate: ref[0].Date,
		ReferenceThreshold: threshold, NearFrom: portNearFrom, Sets: sets,
	}
	grid := thresholdsFrom(portFineFrom)
	arm := func(name string, of []Sims, model string) (PortArm, error) {
		a := PortArm{Name: name}
		var curves []Curve
		for _, set := range sets {
			sm, err := simsOf(of, model, set)
			if err != nil {
				return a, err
			}
			a.Build = sm.Build
			a.AtReference = append(a.AtReference, pointAt(sm.Pairs, threshold, true))
			curves = append(curves, sweepOver(grid, name, set, sm.Pairs, true, target))
		}
		a.Own = JointOf(name, true, curves)
		return a, nil
	}
	base, err := arm(ArmCommitted, ref, s.ReferenceModel)
	if err != nil {
		return s, err
	}
	s.Arms = append(s.Arms, base)
	for _, pa := range portArms {
		a, err := arm(pa.name, sims, pa.name)
		if err != nil {
			return s, err
		}
		if a.Diffs, err = diffsOf(sims, pa.name, ref, s.ReferenceModel, sets); err != nil {
			return s, err
		}
		for _, set := range sets {
			x, _ := simsOf(sims, pa.name, set)
			r, _ := simsOf(ref, s.ReferenceModel, set)
			n := 0
			for i := range x.Pairs {
				n += b2i(hit(x.Pairs[i], threshold, false) != hit(r.Pairs[i], threshold, false))
			}
			a.ChangedSide = append(a.ChangedSide, n)
		}
		s.Arms = append(s.Arms, a)
	}
	for _, names := range portCrosses {
		x, err := s.cross(sims, names[0], names[1])
		if err != nil {
			return s, err
		}
		s.Crosses = append(s.Crosses, x)
	}
	s.Showcase = s.chooseShowcase()
	return s, nil
}

// Arm is the named arm's result, nil if there is none.
func (s *PortSummary) Arm(name string) *PortArm {
	for i := range s.Arms {
		if s.Arms[i].Name == name {
			return &s.Arms[i]
		}
	}
	return nil
}

func (s *PortSummary) cross(sims []Sims, a, b string) (PortCross, error) {
	x := PortCross{A: a, B: b}
	var err error
	if x.Diffs, err = diffsOf(sims, a, sims, b, s.Sets); err != nil {
		return x, err
	}
	ownA, ownB := s.Arm(a).Own, s.Arm(b).Own
	var near []float64
	for i, set := range s.Sets {
		sa, _ := simsOf(sims, a, set)
		sb, _ := simsOf(sims, b, set)
		for j := range sa.Pairs {
			if sb.Pairs[j].Cos >= portNearFrom {
				near = append(near, sa.Pairs[j].Cos-sb.Pairs[j].Cos)
			}
		}
		if ownB.Found {
			x.AAtB = append(x.AAtB, pointAt(sa.Pairs, ownB.Threshold, true))
		}
		if ownA.Found {
			x.BAtA = append(x.BAtA, pointAt(sb.Pairs, ownA.Threshold, true))
		}
		if i > 0 || !ownA.Found || !ownB.Found {
			continue
		}
		for j := range sa.Pairs {
			if !sa.Pairs[j].Same {
				continue
			}
			ha, hb := hit(sa.Pairs[j], ownA.Threshold, true), hit(sb.Pairs[j], ownB.Threshold, true)
			x.Both += b2i(ha && hb)
			x.OnlyA += b2i(ha && !hb)
			x.OnlyB += b2i(hb && !ha)
		}
	}
	x.Near = diffStats(AllSets, near)
	return x, nil
}

// chooseShowcase applies ShowcaseRule.
func (s *PortSummary) chooseShowcase() PortShowcase {
	out := PortShowcase{Rule: ShowcaseRule}
	fp32 := s.Arm(ArmFP32)
	if fp32 == nil || !fp32.Own.Found {
		return out
	}
	want := fp32.Own.PerSet[0].HitRate
	var best *PortArm
	for _, name := range vectorArms {
		a := s.Arm(name)
		if a == nil || !a.Own.Found || a.Build == nil {
			continue
		}
		if p := a.Own.PerSet[0].HitRate.P; p < want.Low || p > want.High {
			continue
		}
		if best == nil || a.Build.Bytes < best.Build.Bytes {
			best = a
		}
	}
	out.Qualifies = best != nil && best.Name != ArmFP32
	if !out.Qualifies {
		if best = s.Arm(ArmINT8); best == nil || !best.Own.Found {
			return out
		}
	}
	out.Arm, out.Threshold = best.Name, best.Own.Threshold
	return out
}

// diffsOf compares two runs pair by pair, per set and over all sets.
func diffsOf(as []Sims, a string, bs []Sims, b string, sets []string) ([]PortDiff, error) {
	var out []PortDiff
	var all []float64
	for _, set := range sets {
		sa, err := simsOf(as, a, set)
		if err != nil {
			return nil, err
		}
		sb, err := simsOf(bs, b, set)
		if err != nil {
			return nil, err
		}
		if len(sa.Pairs) > len(sb.Pairs) {
			return nil, fmt.Errorf("cache-port: %s has %d pairs on %s and %s %d", a, len(sa.Pairs), set, b, len(sb.Pairs))
		}
		d := make([]float64, len(sa.Pairs))
		for i := range sa.Pairs {
			if sa.Pairs[i].ID != sb.Pairs[i].ID {
				return nil, fmt.Errorf("cache-port: pair %d on %s is %s for %s and %s for %s", i, set, sa.Pairs[i].ID, a, sb.Pairs[i].ID, b)
			}
			d[i] = sa.Pairs[i].Cos - sb.Pairs[i].Cos
		}
		out = append(out, diffStats(set, d))
		all = append(all, d...)
	}
	return append(out, diffStats(AllSets, all)), nil
}

func diffStats(set string, d []float64) PortDiff {
	out := PortDiff{Set: set, Pairs: len(d)}
	if len(d) == 0 {
		return out
	}
	n := float64(len(d))
	var sum, sq float64
	abs := make([]float64, len(d))
	for i, v := range d {
		sum += v
		abs[i] = math.Abs(v)
	}
	mean := sum / n
	for _, v := range d {
		sq += (v - mean) * (v - mean)
	}
	slices.Sort(abs)
	rank := func(q float64) float64 { return round6(abs[max(int(math.Ceil(q*n))-1, 0)]) }
	out.Mean, out.SD = round6(mean), round6(math.Sqrt(sq/n))
	out.AbsP50, out.AbsP99, out.AbsMax = rank(0.5), rank(0.99), rank(1)
	return out
}

// nodeEmbedder is a running embed.mjs: one JSON line in, one out, per
// text.
type nodeEmbedder struct {
	name   string
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	build  PortBuild
	closed bool
}

var _ embed.Embedder = (*nodeEmbedder)(nil)

// startNode starts the embedder process and reads its first line.
func startNode(ctx context.Context, name, bin string, args ...string) (*nodeEmbedder, error) {
	n := &nodeEmbedder{name: name, cmd: exec.CommandContext(ctx, bin, args...)}
	n.cmd.Stderr = os.Stderr
	var err error
	if n.in, err = n.cmd.StdinPipe(); err != nil {
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	out, err := n.cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	if err := n.cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	n.out = bufio.NewReader(out)
	if err := n.read(&n.build); err != nil {
		return nil, errors.Join(err, n.Close())
	}
	return n, nil
}

func (n *nodeEmbedder) read(v any) error {
	line, err := n.out.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read from the embedder: %w", err)
	}
	if err := json.Unmarshal(line, v); err != nil {
		return fmt.Errorf("read from the embedder: %w", err)
	}
	return nil
}

// Model implements embed.Embedder.
func (n *nodeEmbedder) Model() string { return n.name }

// Embed implements embed.Embedder. The process embeds one text at a time
// whatever the length of texts.
func (n *nodeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for _, t := range texts {
		b, err := json.Marshal(t)
		if err != nil {
			return nil, fmt.Errorf("embed: %w", err)
		}
		if _, err := n.in.Write(append(b, '\n')); err != nil {
			return nil, fmt.Errorf("write to the embedder: %w", err)
		}
		var reply struct {
			Tokens int    `json:"tokens"`
			Vector string `json:"vector"`
		}
		if err := n.read(&reply); err != nil {
			return nil, err
		}
		v, err := decodeVector(reply.Vector)
		if err != nil {
			return nil, err
		}
		if len(v) == 0 || (len(out) > 0 && len(v) != len(out[0])) {
			return nil, embed.ErrDimensions
		}
		n.build.MaxTokens = max(n.build.MaxTokens, reply.Tokens)
		out = append(out, v)
	}
	return out, nil
}

// Close ends the process and reports how it exited. Later calls do
// nothing.
func (n *nodeEmbedder) Close() error {
	if n.closed {
		return nil
	}
	n.closed = true
	_ = n.in.Close()
	if err := n.cmd.Wait(); err != nil {
		return fmt.Errorf("embedder: %w", err)
	}
	return nil
}

func encodeVector(v []float32) string {
	b := make([]byte, 0, 4*len(v))
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
	}
	return base64.StdEncoding.EncodeToString(b)
}

func decodeVector(s string) ([]float32, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("decode vector: %w", err)
	}
	if len(b)%4 != 0 {
		return nil, fmt.Errorf("decode vector: %d bytes is not a list of float32", len(b))
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v, nil
}

// ollamaBuild asks Ollama which file it serves under name.
func ollamaBuild(ctx context.Context, base, name string) (*PortBuild, error) {
	get := func(path string, v any) error {
		b, err := get(ctx, http.DefaultClient, strings.TrimRight(base, "/")+path)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, v)
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := get("/api/version", &version); err != nil {
		return nil, fmt.Errorf("ollama: %w", err)
	}
	var tags struct {
		Models []struct {
			Name    string `json:"name"`
			Size    int64  `json:"size"`
			Digest  string `json:"digest"`
			Details struct {
				Quantization string `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := get("/api/tags", &tags); err != nil {
		return nil, fmt.Errorf("ollama: %w", err)
	}
	for _, m := range tags.Models {
		if m.Name == name || m.Name == name+":latest" {
			return &PortBuild{File: m.Name, SHA256: m.Digest, Bytes: m.Size, Quantization: m.Details.Quantization, Runtime: "Ollama " + version.Version}, nil
		}
	}
	return nil, fmt.Errorf("ollama has no model %s: run `ollama pull %s`", name, name)
}

// printPort writes the summary as text.
func printPort(w io.Writer, s PortSummary) {
	rates := func(p []SweepPoint) string {
		if len(p) == 0 {
			return "none"
		}
		h, f := p[0].HitRate, p[0].FalseHitRate
		return fmt.Sprintf("hit %.2f%% [%.2f, %.2f] false %.2f%% [%.2f, %.2f]", 100*h.P, 100*h.Low, 100*h.High, 100*f.P, 100*f.Low, 100*f.High)
	}
	diff := func(d []PortDiff) string {
		if len(d) == 0 {
			return ""
		}
		a := d[len(d)-1]
		return fmt.Sprintf("diff mean %+.6f sd %.6f |p50| %.6f |p99| %.6f |max| %.6f", a.Mean, a.SD, a.AbsP50, a.AbsP99, a.AbsMax)
	}
	for _, a := range s.Arms {
		_, _ = fmt.Fprintf(w, "%-18s %s changed side %v\n  %s at %.4f: %s\n  %s at own %.4f: %s\n",
			a.Name, diff(a.Diffs), a.ChangedSide, s.Sets[0], s.ReferenceThreshold, rates(a.AtReference), s.Sets[0], a.Own.Threshold, rates(a.Own.PerSet))
	}
	for _, x := range s.Crosses {
		_, _ = fmt.Fprintf(w, "%s against %s: %s\n  %s at %s's threshold: %s\n  %s at %s's threshold: %s\n  positives served by both %d, only %s %d, only %s %d\n",
			x.A, x.B, diff(x.Diffs), x.A, x.B, rates(x.AAtB), x.B, x.A, rates(x.BAtA), x.Both, x.A, x.OnlyA, x.B, x.OnlyB)
	}
	_, _ = fmt.Fprintf(w, "showcase: %s at %.4f (qualifies: %v)\n", s.Showcase.Arm, s.Showcase.Threshold, s.Showcase.Qualifies)
}
