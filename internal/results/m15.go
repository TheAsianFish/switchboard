package results

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/TheAsianFish/switchboard/internal/bench"
)

// M15Dir is the subdirectory written by eval/bench/outside.sh.
const M15Dir = "m15-outside"

// The arms of the outside comparison, as outside.sh names them.
const (
	armDirect      = "direct"
	armSwitchboard = "switchboard"
	armLiteLLM1    = "litellm-1"
	armLiteLLM2    = "litellm-2"
)

// The rules PLAN.md (M15) fixed before the run: a run is saturated if it
// completed less than m15MinCompleted of its schedule, returned any error,
// or its queue grew: the median of the window's last quarter over
// m15MaxGrowth times that of its first.
const (
	m15MinCompleted = 0.99
	m15MaxGrowth    = 1.5
)

// M15Meta is outside.sh's meta.json.
type M15Meta struct {
	Commit      string   `json:"commit"`
	Date        string   `json:"date"`
	Command     string   `json:"command"`
	Passes      int      `json:"passes"`
	Arms        []string `json:"arms"`
	GatewayCPUs string   `json:"gateway_cpus"`
	LoadCPUs    string   `json:"load_cpus"`
	MemoryLimit string   `json:"memory_limit"`
	Topology    string   `json:"topology"`
	LiteLLM     struct {
		Version string `json:"version"`
		Image   string `json:"image"`
	} `json:"litellm"`
	FakeProvider FakeSettings `json:"fake_provider"`
}

// M15 is Switchboard and the LiteLLM proxy under one protocol.
type M15 struct {
	Meta     M15Meta
	Rows     []M15Row
	Checks   []M11Check
	Hardware string
	Date     string
	Window   string
	// MaxSendDelayP99 is the generator's worst p99 lag in any run, ms.
	MaxSendDelayP99 string
	Headline        string
}

// M15Row is one arm at one mode and rate, its passes pooled.
type M15Row struct {
	Mode, Metric, Rate, Arm string
	Requests                string
	// Completed is the share of the schedule that succeeded, all passes.
	Completed string
	// Saturated says why the cell is not an overhead; empty if it held.
	Saturated string
	P50, P99  string
	// Added is this arm minus direct; Spread50 and Spread99 the smallest
	// and largest of the per-pass differences.
	Added50, Added99   Est
	Spread50, Spread99 string
	// Reported50 and Reported99 are the proxy's own overhead header.
	Reported50, Reported99 string
	Cores, CPUPerRequest   string
	Memory                 string

	stream     bool
	rate       float64
	arm        string
	reported50 float64
}

// m15Container is the gateway container's cgroup figures for one run.
type m15Container struct {
	WindowSeconds float64 `json:"window_seconds"`
	CPUSeconds    float64 `json:"cpu_seconds"`
	PeakMemory    int64   `json:"peak_memory_bytes"`
	AnonAfter     int64   `json:"anon_bytes_after"`
}

// m15Run is one arm's run in one pass.
type m15Run struct {
	res       bench.Result
	container m15Container
}

func (r *m15Run) samples() []float64 {
	if r.res.Config.Stream {
		return r.res.Samples.TTFTMS
	}
	return r.res.Samples.LatencyMS
}

// saturated says why the run cannot be read as an overhead, or "".
func (r *m15Run) saturated() string {
	ok, n := r.res.Outcomes[bench.OutcomeOK], r.res.Requests
	switch {
	case n == 0 || float64(ok) < m15MinCompleted*float64(n):
		return "schedule not completed"
	case r.res.Errors() > 0:
		return "errors"
	}
	// Samples are in schedule order.
	xs := r.samples()
	q := len(xs) / 4
	if q == 0 {
		return "no samples"
	}
	if median(xs[len(xs)-q:]) > m15MaxGrowth*median(xs[:q]) {
		return "queue growing"
	}
	return ""
}

func median(xs []float64) float64 {
	s := slices.Sorted(slices.Values(xs))
	return s[rank(50, len(s))-1]
}

// LoadM15 reads the outside comparison alone. H2 needs Q1, so its check
// reads as not run.
func LoadM15(resultsDir string) (*M15, error) {
	return loadM15(filepath.Join(resultsDir, M15Dir), nil)
}

func loadM15(dir string, q1 *Q1) (*M15, error) {
	m := &M15{}
	switch err := readJSON(filepath.Join(dir, "meta.json"), &m.Meta); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	type cell struct {
		stream bool
		rate   float64
	}
	runs := map[cell]map[string][]*m15Run{}
	hardware, windows := map[string]bool{}, map[string]bool{}
	var maxDelay float64
	for pass := 1; pass <= m.Meta.Passes; pass++ {
		files, err := filepath.Glob(filepath.Join(dir, fmt.Sprintf("pass-%d", pass), "*.json"))
		if err != nil {
			return nil, fmt.Errorf("results: %w", err)
		}
		for _, f := range files {
			base := strings.TrimSuffix(filepath.Base(f), ".json")
			if strings.HasSuffix(base, ".container") {
				continue
			}
			i := slices.IndexFunc(m.Meta.Arms, func(a string) bool { return strings.HasPrefix(base, a+"-") })
			r := &m15Run{}
			if err := readJSON(f, &r.res); err != nil {
				return nil, err
			}
			if i < 0 || r.res.Samples == nil {
				return nil, fmt.Errorf("results: %s: not a run of a listed arm with samples", f)
			}
			arm := m.Meta.Arms[i]
			if arm != armDirect {
				if err := readJSON(strings.TrimSuffix(f, ".json")+".container.json", &r.container); err != nil {
					return nil, err
				}
			}
			c := cell{r.res.Config.Stream, r.res.Config.Rate}
			if runs[c] == nil {
				runs[c] = map[string][]*m15Run{}
			}
			runs[c][arm] = append(runs[c][arm], r)
			hardware[describeHardware(r.res.Hardware)] = true
			windows[fmt.Sprintf("%s s after %s s warm-up", num(r.res.Config.DurationSec), num(r.res.Config.WarmupSec))] = true
			maxDelay = max(maxDelay, r.res.SendDelay.P99)
		}
	}
	cells := make([]cell, 0, len(runs))
	for c := range runs {
		cells = append(cells, c)
	}
	slices.SortFunc(cells, func(a, b cell) int {
		if a.stream != b.stream {
			if a.stream {
				return 1
			}
			return -1
		}
		return int(math.Copysign(1, a.rate-b.rate))
	})
	for _, c := range cells {
		direct := runs[c][armDirect]
		base := newBoot(m15Name(armDirect, c.stream, c.rate), m15Pool(direct, (*m15Run).samples))
		for _, arm := range m.Meta.Arms {
			rs := runs[c][arm]
			if len(rs) != m.Meta.Passes || len(direct) != m.Meta.Passes {
				return nil, fmt.Errorf("results: %s: %s has %d of %d passes at %v requests per second", dir, arm, len(rs), m.Meta.Passes, c.rate)
			}
			m.Rows = append(m.Rows, m15Row(arm, c.stream, c.rate, rs, direct, base))
		}
	}
	m.Hardware = strings.Join(sortedKeys(hardware), "; ")
	m.Window = strings.Join(sortedKeys(windows), "; ")
	m.MaxSendDelayP99 = fmt.Sprintf("%.2f", maxDelay)
	m.Date = day(m.Meta.Date)
	m.Checks = m15Checks(m, q1)
	m.Headline = m15Headline(m)
	return m, nil
}

// row finds an arm's cell; nil if it was not run.
func (m *M15) row(arm string, stream bool, rate float64) *M15Row {
	for i := range m.Rows {
		if r := &m.Rows[i]; r.arm == arm && r.stream == stream && r.rate == rate {
			return r
		}
	}
	return nil
}

// Cell is an arm's row for prose; an error if it was not run.
func (m *M15) Cell(arm string, stream bool, rate float64) (*M15Row, error) {
	if r := m.row(arm, stream, rate); r != nil {
		return r, nil
	}
	return nil, fmt.Errorf("no cell %s stream=%v at %v", arm, stream, rate)
}

func m15Pool(rs []*m15Run, of func(*m15Run) []float64) []float64 {
	var xs []float64
	for _, r := range rs {
		xs = append(xs, of(r)...)
	}
	return xs
}

// m15Name seeds a cell's bootstrap.
func m15Name(arm string, stream bool, rate float64) string {
	return fmt.Sprintf("m15 %s %s %v", arm, modeName(stream), rate)
}

// m15Row pools an arm's passes; base is the direct passes' bootstrap.
func m15Row(arm string, stream bool, rate float64, runs, direct []*m15Run, base *boot) M15Row {
	const none = "—"
	row := M15Row{Mode: "non-streaming", Metric: "total", Rate: num(rate), Arm: arm, arm: arm, stream: stream, rate: rate,
		Spread50: none, Spread99: none, Reported50: none, Reported99: none, Cores: none, CPUPerRequest: none, Memory: none}
	if stream {
		row.Mode, row.Metric = "streaming", "TTFT"
	}
	var ok, n int
	var cpu, wall float64
	var peak int64
	for _, r := range runs {
		ok += r.res.Outcomes[bench.OutcomeOK]
		n += r.res.Requests
		cpu += r.container.CPUSeconds
		wall += r.container.WindowSeconds
		peak = max(peak, r.container.PeakMemory)
		if why := r.saturated(); why != "" && row.Saturated == "" {
			row.Saturated = why
		}
	}
	row.Requests = thousands(strconv.Itoa(n))
	row.Completed = pct1(float64(ok) / float64(n))
	if arm != armDirect && wall > 0 {
		row.Cores = cores(cpu, wall)
		row.Memory = fmt.Sprintf("%.0f", float64(peak)/(1<<20))
	}
	if row.Saturated != "" {
		row.P50, row.P99 = none, none
		return row
	}
	if arm != armDirect && wall > 0 {
		row.CPUPerRequest = msf(1000 * cpu / (wall * rate))
	}
	if arm == armDirect {
		row.P50, row.P99 = msf(base.p50), msf(base.p99)
		return row
	}
	own := newBoot(m15Name(arm, stream, rate), m15Pool(runs, (*m15Run).samples))
	row.P50, row.P99 = msf(own.p50), msf(own.p99)
	row.Added50, row.Added99 = sub(own, base).ests()
	var d50, d99 []float64
	for i, r := range runs {
		a, b := slices.Sorted(slices.Values(r.samples())), slices.Sorted(slices.Values(direct[i].samples()))
		d50 = append(d50, a[rank(50, len(a))-1]-b[rank(50, len(b))-1])
		d99 = append(d99, a[rank(99, len(a))-1]-b[rank(99, len(b))-1])
	}
	spread := func(d []float64) string { return added(slices.Min(d)) + " to " + added(slices.Max(d)) }
	row.Spread50, row.Spread99 = spread(d50), spread(d99)
	if rep := m15Pool(runs, func(r *m15Run) []float64 { return r.res.Samples.ReportedMS }); len(rep) > 0 {
		slices.Sort(rep)
		row.reported50 = rep[rank(50, len(rep))-1]
		row.Reported50, row.Reported99 = msf(row.reported50), msf(rep[rank(99, len(rep))-1])
	}
	return row
}

// m15Checks marks M15's hypotheses by the bars in PLAN.md.
func m15Checks(m *M15, q1 *Q1) []M11Check {
	const notRun = "not run"
	h1 := M11Check{Hypothesis: "One LiteLLM worker adds 3 to 12 ms at p50 and over 20 ms at p99 at 200 req/s, non-streaming", Measured: notRun, Held: "no"}
	if r := m.row(armLiteLLM1, false, 200); r != nil {
		if r.Saturated != "" {
			h1.Measured = fmt.Sprintf("saturated: %s of the schedule completed, on %s cores", r.Completed, r.Cores)
		} else {
			h1.Measured = fmt.Sprintf("%s ms at p50, %s ms at p99", r.Added50, r.Added99)
			h1.Held = yesNo(r.Added50.v >= 3 && r.Added50.v <= 12 && r.Added99.v > 20)
		}
	}
	h2 := M11Check{Hypothesis: "Switchboard in the same limits stays within 0.2 ms of Q1's passthrough at p50 (200 req/s, non-streaming)", Measured: notRun, Held: "no"}
	if r := m.row(armSwitchboard, false, 200); r != nil && q1 != nil && q1.Breakdown != nil {
		if none := q1.Breakdown.Row("none"); none != nil && none.TotalP50.ok {
			h2.Measured = fmt.Sprintf("%s ms pooled (passes %s) against Q1's %s", r.Added50, r.Spread50, none.TotalP50.Point())
			h2.Held = yesNo(r.Added50.ok && math.Abs(r.Added50.v-none.TotalP50.v) <= 0.2)
		}
	}
	h3 := M11Check{Hypothesis: "LiteLLM's own overhead header reports less than the client-side difference at every rate (p50)", Measured: "no unsaturated cell"}
	var less, cells int
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, r := range m.Rows {
		if !strings.HasPrefix(r.arm, "litellm") || r.Saturated != "" {
			continue
		}
		cells++
		if r.Reported50 != "—" && r.reported50 < r.Added50.v {
			less++
		}
		share := r.reported50 / r.Added50.v
		lo, hi = min(lo, share), max(hi, share)
	}
	if cells > 0 {
		h3.Measured = fmt.Sprintf("less in %d of %d unsaturated cells; it reports %.0f%% to %.0f%% of the difference", less, cells, 100*lo, 100*hi)
	}
	h3.Held = yesNo(cells > 0 && less == cells)
	return []M11Check{h1, h2, h3}
}

// m15Headline compares one LiteLLM worker with Switchboard at the highest
// non-streaming rate both held.
func m15Headline(m *M15) string {
	var sb, ll *M15Row
	for i := range m.Rows {
		r := &m.Rows[i]
		if r.stream || r.arm != armLiteLLM1 || r.Saturated != "" {
			continue
		}
		if s := m.row(armSwitchboard, false, r.rate); s != nil && s.Saturated == "" {
			sb, ll = s, r
		}
	}
	if sb == nil {
		return ""
	}
	return fmt.Sprintf("beside LiteLLM %s on the same two CPUs at %s req/s: %s ms p50 against %s ms with one worker, %s against %s ms of CPU per request",
		m.Meta.LiteLLM.Version, sb.Rate, sb.Added50.Point(), ll.Added50.Point(), sb.CPUPerRequest, ll.CPUPerRequest)
}
