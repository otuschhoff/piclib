//go:build performance

package performance_test

import (
	"io/fs"
	"testing"

	"github.com/otuschhoff/piclib"
)

func BenchmarkEmbeddedIndex(b *testing.B) {
	assets, err := piclib.Frontend()
	if err != nil {
		b.Fatal(err)
	}
	index, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(index)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := fs.ReadFile(assets, "index.html"); err != nil {
			b.Fatal(err)
		}
	}
}
