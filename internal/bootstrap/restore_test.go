package bootstrap

import (
	"io"
	"testing"
)

func TestOfflineRestoreFlagsAreStandalone(t *testing.T) {
	valid := [][]string{
		{"--restore-backup", "backup.tar.gz", "--library", "fresh"},
		{"--restore-portable", "portable.tar.gz", "--library", "fresh", "--restore-originals", "originals"},
	}
	for _, args := range valid {
		if _, err := Parse(args, io.Discard); err != nil {
			t.Fatal(args, err)
		}
	}
	invalid := [][]string{
		{"--restore-backup", "b"},
		{"--restore-backup", "b", "--library", "fresh", "--server"},
		{"--restore-backup", "b", "--library", "fresh", "--serve"},
		{"--restore-backup", "b", "--library", "fresh", "--version"},
		{"--restore-backup", "b", "--library", "fresh", "--restore-originals", "o"},
		{"--restore-backup", "b", "--library", "fresh", "--restore-portable", "p"},
		{"--restore-portable", "p", "--library", "fresh"},
		{"--restore-watermark", "w"},
	}
	for _, args := range invalid {
		if _, err := Parse(args, io.Discard); err == nil {
			t.Fatal("accepted conflicting offline flags", args)
		}
	}
}
