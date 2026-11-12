package catalog

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestComparisonKeysAgainstLocalFilesystem(t *testing.T) {
	dir := t.TempDir()
	collides := func(first, second string) bool {
		t.Helper()
		file, err := os.OpenFile(filepath.Join(dir, first), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		next, err := os.OpenFile(filepath.Join(dir, second), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			if err := next.Close(); err != nil {
				t.Fatal(err)
			}
			return false
		}
		if !errors.Is(err, os.ErrExist) {
			t.Fatal(err)
		}
		return true
	}
	sensitive := !collides("case-probe", "CASE-PROBE")
	normalization := "none"
	if collides("norm-é", "norm-e\u0301") {
		normalization = "NFC"
	}
	for _, pair := range [][2]string{
		{"A.JPG", "a.jpg"}, {"é.jpg", "e\u0301.jpg"}, {"Σ.jpg", "ς.jpg"},
		{"ß.jpg", "ss.jpg"}, {"K.jpg", "K.jpg"}, {"İ.jpg", "i\u0307.jpg"},
		{"ligature-ﬃ.jpg", "ligature-ffi.jpg"},
	} {
		a, err := pathKey(pair[0], sensitive, normalization)
		if err != nil {
			t.Fatal(err)
		}
		b, err := pathKey(pair[1], sensitive, normalization)
		if err != nil {
			t.Fatal(err)
		}
		if actual := collides(pair[0], pair[1]); actual != (a == b) {
			t.Fatalf("comparison policy disagrees with local filesystem for %q / %q (case-sensitive %v, normalization %s)", pair[0], pair[1], sensitive, normalization)
		}
	}
}
