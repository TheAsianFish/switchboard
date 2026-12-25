package results

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAsianFish/switchboard/internal/bench"
)

// writeM15 writes a two-pass run at 50 and 200 requests per second in which
// direct takes 21 ms, Switchboard 21.4 and LiteLLM 35, of which its header
// reports 8. edit changes a run before it is written.
func writeM15(t *testing.T, edit func(arm string, pass int, r *bench.Result)) string {
	t.Helper()
	dir := t.TempDir()
	write := func(path string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	latency := map[string]float64{armDirect: 21, armSwitchboard: 21.4, armLiteLLM1: 35, armLiteLLM2: 34}
	arms := []string{armDirect, armSwitchboard, armLiteLLM1, armLiteLLM2}
	meta := M15Meta{Passes: 2, Arms: arms, Date: "2026-12-24T00:00:00Z"}
	meta.LiteLLM.Version = "v1"
	write(filepath.Join(dir, "meta.json"), meta)
	for pass := 1; pass <= 2; pass++ {
		for _, arm := range arms {
			for _, rate := range []float64{50, 200} {
				const n = 100
				r := bench.Result{Config: bench.ConfigEcho{Rate: rate, DurationSec: 20}, Requests: n,
					Outcomes: map[string]int{bench.OutcomeOK: n}, Samples: &bench.Samples{}}
				for range n {
					r.Samples.LatencyMS = append(r.Samples.LatencyMS, latency[arm]+0.1*float64(pass-1))
					if strings.HasPrefix(arm, "litellm") {
						r.Samples.ReportedMS = append(r.Samples.ReportedMS, 8)
					}
				}
				if edit != nil {
					edit(arm, pass, &r)
				}
				base := filepath.Join(dir, fmt.Sprintf("pass-%d", pass), fmt.Sprintf("%s-nonstream-%v", arm, rate))
				write(base+".json", r)
				if arm != armDirect {
					write(base+".container.json", m15Container{WindowSeconds: 20, CPUSeconds: 10, PeakMemory: int64(pass) << 20})
				}
			}
		}
	}
	return dir
}

func m15Q1() *Q1 {
	return &Q1{Breakdown: &Q1Breakdown{Rows: []BreakdownRow{{Config: "none", TotalP50: Est{ok: true, v: 0.37}}}}}
}

func TestM15Rows(t *testing.T) {
	t.Parallel()
	m, err := loadM15(writeM15(t, nil), m15Q1())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Rows) != 8 || m.Rows[0].Rate != "50" || m.Rows[0].Arm != armDirect {
		t.Fatalf("rows = %+v", m.Rows)
	}
	r := m.row(armLiteLLM1, false, 50)
	// Ten CPU seconds over 20 s at 50 per second are 10 ms a request.
	if r.Added50.Point() != "+14.00" || r.Spread50 != "+14.00 to +14.00" || r.Reported50 != "8.00" ||
		r.Cores != "0.50" || r.CPUPerRequest != "10.00" || r.Memory != "2" || r.Requests != "200" || r.Saturated != "" {
		t.Errorf("litellm-1 at 50 = %+v", r)
	}
	if !strings.Contains(m.Headline, "at 200 req/s: +0.40 ms p50 against +14.00 ms") {
		t.Errorf("headline = %q", m.Headline)
	}
	if got, err := loadM15(t.TempDir(), nil); got != nil || err != nil {
		t.Errorf("nothing measured: %+v, %v", got, err)
	}
}

// TestM15Saturation: each rule alone, in one pass of two, withholds the
// cell's overhead.
func TestM15Saturation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		edit func(*bench.Result)
		want string
	}{
		{"held", func(*bench.Result) {}, ""},
		{"exactly 99%, one dropped", func(r *bench.Result) { r.Outcomes = map[string]int{"ok": 99, "dropped": 1} }, "errors"},
		{"98%", func(r *bench.Result) { r.Outcomes = map[string]int{"ok": 98, "timeout": 2} }, "schedule not completed"},
		{"queue grows, nothing fails", func(r *bench.Result) {
			for i := range r.Samples.LatencyMS {
				r.Samples.LatencyMS[i] += 5000 * float64(i) / 100
			}
		}, "queue growing"},
		{"slow start only", func(r *bench.Result) { r.Samples.LatencyMS[0] = 9000 }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m, err := loadM15(writeM15(t, func(arm string, pass int, r *bench.Result) {
				if arm == armLiteLLM1 && pass == 2 && r.Config.Rate == 200 {
					tt.edit(r)
				}
			}), m15Q1())
			if err != nil {
				t.Fatal(err)
			}
			r := m.row(armLiteLLM1, false, 200)
			if r.Saturated != tt.want || (tt.want == "") != r.Added50.ok {
				t.Errorf("saturated = %q (added %s), want %q", r.Saturated, r.Added50, tt.want)
			}
			if other := m.row(armLiteLLM1, false, 50); other.Saturated != "" {
				t.Errorf("the other rate is saturated: %q", other.Saturated)
			}
		})
	}
}

func TestM15Checks(t *testing.T) {
	t.Parallel()
	shift := func(arm string, by float64, tail float64) func(string, int, *bench.Result) {
		return func(a string, _ int, r *bench.Result) {
			if a != arm || r.Config.Rate != 200 {
				return
			}
			for i := range r.Samples.LatencyMS {
				r.Samples.LatencyMS[i] += by
				if i%20 == 0 {
					r.Samples.LatencyMS[i] += tail
				}
			}
		}
	}
	tests := []struct {
		name string
		edit func(string, int, *bench.Result)
		want string
	}{
		{"14 ms is over the band", nil, "no yes yes"},
		{"in the band with a tail", shift(armLiteLLM1, -5, 30), "yes yes yes"},
		{"in the band without one", shift(armLiteLLM1, -5, 0), "no yes yes"},
		{"Switchboard drifts", shift(armSwitchboard, 0.3, 0), "no no yes"},
		{"header above the difference", shift(armLiteLLM2, -6, 0), "no yes no"},
		{"saturated", func(a string, _ int, r *bench.Result) {
			if a == armLiteLLM1 {
				r.Outcomes = map[string]int{"ok": 50, "timeout": 50}
			}
		}, "no yes yes"},
	}
	for _, tt := range tests {
		m, err := loadM15(writeM15(t, tt.edit), m15Q1())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range m.Checks {
			got = append(got, c.Held)
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("%s: held = %v, want %s (%+v)", tt.name, got, tt.want, m.Checks)
		}
	}
}

func TestM15RejectsMissingPass(t *testing.T) {
	t.Parallel()
	dir := writeM15(t, nil)
	if err := os.Remove(filepath.Join(dir, "pass-2", "litellm-2-nonstream-200.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := loadM15(dir, nil); err == nil {
		t.Error("a run with a missing pass was rendered")
	}
}
