package results

import (
	"os"
	"path/filepath"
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
	write(`{"threshold": 0.9989, "bar": 0.0005, "max_difference": 0.0006, "changed_side": 1, "pairs": [{"id": "a"}, {"id": "b"}],
		"first_view": [{"file": "gateway.wasm", "bytes": 12000000, "gzip_bytes": 3000000}, {"file": "index.html", "bytes": 500000, "gzip_bytes": 100000}],
		"on_typing": [{"file": "m.onnx", "bytes": 45000000, "gzip_bytes": 41000000}]}`)
	m, err := loadM16(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Held != "no" || m.Changed != "1 of 2" || m.Max != "0.0006000" {
		t.Errorf("held %s, changed %s, max %s", m.Held, m.Changed, m.Max)
	}
	if m.FirstView != (M16Download{"12.5 MB", "3.1 MB"}) || m.Gateway != (M16Download{"12.0 MB", "3.0 MB"}) || m.OnTyping.Gzip != "41.0 MB" {
		t.Errorf("sizes %+v %+v %+v", m.FirstView, m.Gateway, m.OnTyping)
	}
	write(`{"pairs": []}`)
	if _, err := loadM16(dir); err == nil {
		t.Error("a run without pairs loaded")
	}
}
