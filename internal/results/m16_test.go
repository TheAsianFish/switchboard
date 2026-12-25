package results

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestM16(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if m, err := loadM16(dir); m != nil || err != nil {
		t.Fatalf("not measured: %v, %v", m, err)
	}
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "summary.json"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"threshold": 0.9989, "bar": 0.0005, "max_difference": 0.0006, "changed_side": 1, "pairs": [{"id": "a", "recorded": 0.9}, {"id": "b", "recorded": 0.9991}],
		"first_view": [{"file": "gateway.wasm", "bytes": 12000000, "gzip_bytes": 3000000}, {"file": "index.html", "bytes": 500000, "gzip_bytes": 100000}],
		"on_typing": [{"file": "m.onnx", "bytes": 45000000, "gzip_bytes": 41000000}]}`)
	m, err := loadM16(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Held != "no" || m.Changed != "1 of 2" || m.Max != "0.0006000" {
		t.Errorf("held %s, changed %s, max %s", m.Held, m.Changed, m.Max)
	}
	if m.Nearest != "0.000200" || m.NearestID != "b" {
		t.Errorf("nearest %s (%s)", m.Nearest, m.NearestID)
	}
	if m.FirstView != (M16Download{"12.5 MB", "3.1 MB"}) || m.Gateway != (M16Download{"12.0 MB", "3.0 MB"}) || m.OnTyping.Gzip != "41.0 MB" {
		t.Errorf("sizes %+v %+v %+v", m.FirstView, m.Gateway, m.OnTyping)
	}
	if m.Edge != nil {
		t.Errorf("edge %+v from a run without one", m.Edge)
	}
	write(`{"threshold": 0.9989, "bar": 0.0005, "pairs": [{"id": "a", "recorded": 0.9}],
		"edge": {"from": 5000, "max_difference": 0.0000004, "changed_side": 1, "pairs": [{"id": "c", "recorded": 0.998892}, {"id": "d", "recorded": 0.998904}]}}`)
	if m, err = loadM16(dir); err != nil {
		t.Fatal(err)
	}
	if e := m.Edge; e == nil || *e != (M16Edge{Pairs: 2, From: "5,000", Max: "0.0000004", Changed: "1 of 2", Nearest: "0.000004", Held: "yes"}) {
		t.Errorf("edge %+v", e)
	}
	if want := "; among the 2 pairs nearest it (the closest 0.000004 away), 1 change side"; !strings.HasSuffix(m.Headline, want) {
		t.Errorf("headline %q", m.Headline)
	}
	write(`{"pairs": [{"id": "a"}], "edge": {"pairs": []}}`)
	if _, err := loadM16(dir); err == nil {
		t.Error("a run with an empty edge loaded")
	}
	write(`{"pairs": []}`)
	if _, err := loadM16(dir); err == nil {
		t.Error("a run without pairs loaded")
	}
}
