package catalog

import (
	"encoding/json"
	"math"
	"testing"
)

func TestCanonicalIDEncoding(t *testing.T) {
	for number, token := range map[int64]string{
		1: "1", 31: "z", 32: "10", 1023: "zz", 1024: "100", 32767: "zzz", 32768: "1000",
		10000: "9rg", 20000: "kh0", math.MaxInt64: "7zzzzzzzzzzzz",
	} {
		id, err := EncodeID(number)
		if err != nil || string(id) != token {
			t.Fatalf("encode %d = %q: %v", number, id, err)
		}
		decoded, err := id.Int64()
		if err != nil || decoded != number {
			t.Fatalf("decode %q = %d: %v", token, decoded, err)
		}
		data, err := json.Marshal(id)
		if err != nil || string(data) != `"`+token+`"` {
			t.Fatalf("ID is not an opaque JSON string: %s %v", data, err)
		}
		var restored ID
		if err := json.Unmarshal(data, &restored); err != nil || restored != id {
			t.Fatalf("JSON round trip: %q %v", restored, err)
		}
	}
	for _, invalid := range []string{"", "0", "00", "01", "Z", "i", "l", "o", "u", " 1", "1\n", "+1", "-1", "8zzzzzzzzzzzz", "10000000000000", "é"} {
		if _, err := ParseID(invalid); err == nil {
			t.Fatalf("accepted noncanonical ID %q", invalid)
		}
		if _, err := json.Marshal(ID(invalid)); err == nil {
			t.Fatalf("marshaled corrupt ID %q", invalid)
		}
	}
	for _, invalid := range []int64{0, -1, math.MinInt64} {
		if _, err := EncodeID(invalid); err == nil {
			t.Fatalf("encoded invalid ID %d", invalid)
		}
	}
	for _, data := range []string{`1`, `null`, `""`, `"01"`, `"O"`, `{}`} {
		var id ID
		if err := json.Unmarshal([]byte(data), &id); err == nil {
			t.Fatalf("accepted corrupt JSON ID %s", data)
		}
	}
	var id ID
	for _, stored := range []any{nil, "1", int64(0), float64(1)} {
		if err := id.Scan(stored); err == nil {
			t.Fatalf("accepted invalid stored ID %#v", stored)
		}
	}
}

func FuzzIDRoundTrip(f *testing.F) {
	for _, number := range []int64{1, 31, 32, 1023, 1024, 32767, 32768, math.MaxInt64} {
		f.Add(number)
	}
	f.Fuzz(func(t *testing.T, number int64) {
		id, err := EncodeID(number)
		if number <= 0 {
			if err == nil {
				t.Fatal("encoded nonpositive ID")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := id.Int64()
		if err != nil || decoded != number {
			t.Fatalf("%d -> %q -> %d: %v", number, id, decoded, err)
		}
	})
}
