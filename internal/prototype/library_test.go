package prototype

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"
)

func testLibrary(t testing.TB, count int) *Library {
	t.Helper()
	l, err := New(count, []Asset{{Width: 400, Height: 300, Small: []byte("small"), Large: []byte("large")}})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestPagingAndCursorIsolation(t *testing.T) {
	for _, count := range []int{20_000, 100_000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			l := testLibrary(t, count)
			first, err := l.Page("", "all", "", 0)
			if err != nil || len(first.Items) != 200 || first.Total != count || first.Next == "" {
				t.Fatalf("first page: %+v %v", first, err)
			}
			next, err := l.Page("", "all", first.Next, 0)
			if err != nil || next.Offset != 200 || next.Items[0].Index != 200 {
				t.Fatalf("next page: %+v %v", next, err)
			}
			last, err := l.Page("", "all", "", count-1)
			if err != nil || len(last.Items) != 1 || last.Next != "" {
				t.Fatalf("last page: %+v %v", last, err)
			}
			search, err := l.Page("mOuNtAiN", "all", "", 0)
			if err != nil || len(search.Items) != 200 || !strings.HasPrefix(search.Items[0].Title, "Mountain") {
				t.Fatalf("search: %+v %v", search, err)
			}
			for _, token := range []string{"bad", strings.Repeat("x", 1025), base64.RawURLEncoding.EncodeToString([]byte(`{} {}`))} {
				if _, err := l.Page("", "all", token, 0); err == nil {
					t.Fatal("accepted invalid cursor", token)
				}
			}
			if _, err := l.Page("changed", "all", first.Next, 0); err == nil {
				t.Fatal("accepted another query's cursor")
			}
			l.Tick()
			if _, err := l.Page("", "all", first.Next, 0); err == nil {
				t.Fatal("accepted stale cursor")
			}
			for _, at := range []int{-1, count + 1} {
				if _, err := l.Page("", "all", "", at); err == nil {
					t.Fatal("accepted invalid seek", at)
				}
			}
		})
	}
}

func TestStableSelectionAcrossUnloadedPagesAndOwners(t *testing.T) {
	l := testLibrary(t, 20_000)
	end := l.photos[1200].ID
	ids, err := l.Select("owner", Select{Op: "range", From: "f1", To: end, Scope: "all"})
	if err != nil || len(ids) != 1201 {
		t.Fatalf("range: %d %v", len(ids), err)
	}
	if err := l.AddAlbum("owner", "f1"); err != nil || l.Info().Album != 1201 {
		t.Fatalf("album: %+v %v", l.Info(), err)
	}
	ids, err = l.Select("other", Select{Op: "clear"})
	if err != nil || len(ids) != 0 {
		t.Fatal("selection leaked to another owner")
	}
	ids, err = l.Select("owner", Select{Op: "toggle", To: end})
	if err != nil || len(ids) != 1200 {
		t.Fatalf("toggle: %d %v", len(ids), err)
	}
	ids, err = l.Select("owner", Select{Op: "all", Query: "Mountain", Scope: "album"})
	if err != nil || len(ids) != 400 {
		t.Fatalf("query-relative selection: %d %v", len(ids), err)
	}
	if _, err := l.Select("owner", Select{Op: "range", From: "f1", To: end, Query: "Mountain", Scope: "all"}); err == nil {
		t.Fatal("accepted a range anchor outside query")
	}
	empty, err := l.Select("owner", Select{Op: "all", Query: "not-a-photo", Scope: "all"})
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty search select-all: %v %v", empty, err)
	}
	for i := 0; i < 14; i++ {
		if _, err := l.Select(fmt.Sprint(i), Select{Op: "clear"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.Select("over-cap", Select{Op: "clear"}); err == nil {
		t.Fatal("unbounded selection owners")
	}
	l.selections["owner"].expires = time.Now().Add(-time.Second)
	if _, err := l.Select("over-cap", Select{Op: "clear"}); err != nil {
		t.Fatal("expired owner was not reclaimed", err)
	}
}

func TestDerivativeAndIntentValidation(t *testing.T) {
	l := testLibrary(t, 100)
	for _, id := range []string{"", "../source.orf", "F1", "f01", "f0", "fzzzz"} {
		if _, err := l.Image(id, 320, 1); err == nil {
			t.Fatal("accepted invalid fixture ID", id)
		}
	}
	for _, recipe := range [][2]int{{0, 1}, {4096, 1}, {320, 0}, {320, 4}, {1024, 4}} {
		if _, err := l.Image("f1", recipe[0], recipe[1]); err == nil {
			t.Fatal("accepted invalid recipe", recipe)
		}
	}
	large, err := l.Image("f1", 1024, 3)
	if err != nil || !bytes.Equal(large, []byte("large")) {
		t.Fatal("version derivative", err)
	}
	if _, err := l.Image("f2", 320, 2); err == nil {
		t.Fatal("accepted nonexistent version")
	}
	for _, names := range [][]string{nil, {"/private/photo.orf"}, {"../photo.orf"}, {"a\\b.jpg"}, {"a\x00b"}, {strings.Repeat("x", 201)}, make([]string, 21)} {
		if err := l.Files(names, "test"); err == nil {
			t.Fatal("accepted invalid file intent", names)
		}
	}
	if err := l.Files([]string{"photo.orf"}, "test"); err != nil || !strings.Contains(l.Info().Intent, "were not read or imported") {
		t.Fatal("valid intent", err)
	}
}

func BenchmarkFilteredFirstPage(b *testing.B) {
	for _, count := range []int{20_000, 100_000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			l := testLibrary(b, count)
			b.ResetTimer()
			for b.Loop() {
				if _, err := l.Page("Mountain", "all", "", 0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
