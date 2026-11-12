package apple

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBigEndianWALChecksumsAndLargePages(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "catalog.sqlite")
	db, err := sql.Open("sqlite", main)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []string{"PRAGMA page_size=65536", "PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0", "CREATE TABLE synthetic_large_page(id INTEGER)", "INSERT INTO synthetic_large_page VALUES(1)"} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(main + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(data[8:]) != 65536 {
		t.Fatal("fixture did not use 64 KiB pages")
	}
	binary.BigEndian.PutUint32(data, 0x377f0683)
	var a, b uint32
	add := func(block []byte) {
		for i := 0; i < len(block); i += 8 {
			a += binary.BigEndian.Uint32(block[i:]) + b
			b += binary.BigEndian.Uint32(block[i+4:]) + a
		}
	}
	add(data[:24])
	binary.BigEndian.PutUint32(data[24:], a)
	binary.BigEndian.PutUint32(data[28:], b)
	for at := 32; at < len(data); at += 24 + 65536 {
		add(data[at : at+8])
		add(data[at+24 : at+24+65536])
		binary.BigEndian.PutUint32(data[at+16:], a)
		binary.BigEndian.PutUint32(data[at+20:], b)
	}
	copyMain := filepath.Join(t.TempDir(), "private.sqlite")
	mainBytes, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyMain, mainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyMain+"-wal", data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateWAL(context.Background(), copyMain, copyMain+"-wal"); err != nil {
		t.Fatal(err)
	}
	copyDB, err := openSnapshot(context.Background(), copyMain)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	queryErr := copyDB.QueryRow("SELECT count(*) FROM synthetic_large_page").Scan(&count)
	if err := errors.Join(queryErr, copyDB.Close()); err != nil || count != 1 {
		t.Fatalf("SQLite could not independently read transformed WAL: %d %v", count, err)
	}
	mainBytes[18], mainBytes[19] = 1, 1
	if err := os.WriteFile(copyMain, mainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateWAL(context.Background(), copyMain, copyMain+"-wal"); err == nil || !strings.Contains(err.Error(), "WAL mode") {
		t.Fatal("accepted WAL against a rollback-mode main database or failed for another reason", err)
	}
}
