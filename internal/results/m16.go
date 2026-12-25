package results

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"strconv"
)

// M16Dir is the subdirectory written by site/scripts/measure.mjs.
const M16Dir = "m16-site"

// M16 is what the showcase page costs a visitor, and whether a browser
// reproduces the similarities M14 calibrated the threshold on.
type M16 struct {
	Raw M16Raw
	// FirstView and OnTyping are the downloads before any interaction and
	// the further ones when a visitor types a prompt.
	FirstView, OnTyping     M16Download
	Gateway                 M16Download
	Threshold, Max, Changed string
	// Nearest is the smallest distance of a recorded similarity from the
	// threshold, and NearestID its pair: no difference smaller than it
	// can make a pair change side.
	Nearest, NearestID string
	// Edge is the same check on the pairs picked for being nearest the
	// threshold; nil in a run made before they were typed.
	Edge       *M16Edge
	Date, Held string
	Headline   string
}

// M16Edge is the rendered check on the pairs nearest the threshold.
type M16Edge struct {
	Pairs                       int
	From, Max, Changed, Nearest string
	Held                        string
}

// M16Download is a set of files' size, as stored and gzipped.
type M16Download struct{ Size, Gzip string }

// M16Raw is summary.json.
type M16Raw struct {
	Commit     string    `json:"commit"`
	Date       string    `json:"date"`
	Command    string    `json:"command"`
	CPUModel   string    `json:"cpu_model"`
	NumCPU     int       `json:"num_cpu"`
	Browser    string    `json:"browser"`
	RecordedOn string    `json:"recorded_on"`
	Threshold  float64   `json:"threshold"`
	Bar        float64   `json:"bar"`
	Max        float64   `json:"max_difference"`
	Changed    int       `json:"changed_side"`
	StartMS    float64   `json:"start_ms_median"`
	LookupMS   float64   `json:"lookup_ms_median"`
	EmbedMS    float64   `json:"embed_ms_median"`
	FirstView  []M16File `json:"first_view"`
	OnTyping   []M16File `json:"on_typing"`
	Pairs      []M16Pair `json:"pairs"`
	Edge       *struct {
		From    int       `json:"from"`
		Max     float64   `json:"max_difference"`
		Changed int       `json:"changed_side"`
		Pairs   []M16Pair `json:"pairs"`
	} `json:"edge"`
}

// M16Pair is one pair typed into the page: its id and the similarity M14
// recorded for it.
type M16Pair struct {
	ID       string  `json:"id"`
	Recorded float64 `json:"recorded"`
}

// M16File is one file of the built page.
type M16File struct {
	File  string `json:"file"`
	Bytes int64  `json:"bytes"`
	Gzip  int64  `json:"gzip_bytes"`
}

func loadM16(dir string) (*M16, error) {
	m := &M16{}
	switch err := readJSON(filepath.Join(dir, "summary.json"), &m.Raw); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	r := &m.Raw
	if len(r.Pairs) == 0 {
		return nil, fmt.Errorf("results: %s: no pairs", dir)
	}
	m.FirstView, m.OnTyping = m16Download(r.FirstView...), m16Download(r.OnTyping...)
	for _, f := range r.FirstView {
		if f.File == "gateway.wasm" {
			m.Gateway = m16Download(f)
		}
	}
	m.Threshold, m.Date = threshold(r.Threshold), day(r.Date)
	m.Max = strconv.FormatFloat(r.Max, 'f', 7, 64)
	m.Changed = fmt.Sprintf("%d of %d", r.Changed, len(r.Pairs))
	m.Held = yesNo(r.Max <= r.Bar)
	m.Nearest, m.NearestID = m16Nearest(r.Pairs, r.Threshold)
	if e := r.Edge; e != nil {
		if len(e.Pairs) == 0 {
			return nil, fmt.Errorf("results: %s: no pairs near the threshold", dir)
		}
		m.Edge = &M16Edge{
			Pairs: len(e.Pairs), From: seedCount(e.From), Max: strconv.FormatFloat(e.Max, 'f', 7, 64),
			Changed: fmt.Sprintf("%d of %d", e.Changed, len(e.Pairs)), Held: yesNo(e.Max <= r.Bar),
		}
		m.Edge.Nearest, _ = m16Nearest(e.Pairs, r.Threshold)
	}
	m.Headline = fmt.Sprintf("The cache and router run in a browser tab from a %s download; MiniLM embedded there gives M14's similarities on %d pairs to within %s (bar %s), %s changing side of %s",
		m.FirstView.Gzip, len(r.Pairs), m.Max, num(r.Bar), m.Changed, m.Threshold)
	if m.Edge != nil {
		m.Headline += fmt.Sprintf("; among the %d pairs nearest it (the closest %s away), %d change side", m.Edge.Pairs, m.Edge.Nearest, r.Edge.Changed)
	}
	return m, nil
}

// m16Nearest is the smallest distance of a recorded similarity from the
// threshold, to M14's six decimals, and the pair it belongs to.
func m16Nearest(pairs []M16Pair, threshold float64) (distance, id string) {
	nearest := math.Inf(1)
	for _, p := range pairs {
		if d := math.Abs(p.Recorded - threshold); d < nearest {
			nearest, id = d, p.ID
		}
	}
	return strconv.FormatFloat(nearest, 'f', 6, 64), id
}

func m16Download(files ...M16File) M16Download {
	var raw, gz int64
	for _, f := range files {
		raw += f.Bytes
		gz += f.Gzip
	}
	size := func(b int64) string { return fmt.Sprintf("%.1f MB", float64(b)/1e6) }
	return M16Download{Size: size(raw), Gzip: size(gz)}
}
