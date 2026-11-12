package migration

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func testManifest() Manifest {
	return Manifest{Format: Format, Library: uuid.NewString(), Application: "Synthetic migration contract", Schema: "fixture-v1", Snapshot: strings.Repeat("a", 64), Assets: []Asset{{ID: "asset", Title: "Fixture", Versions: []Version{{ID: "version", Resources: []Resource{{ID: "resource", Kind: "media", Availability: "cloud_only", Format: "jpeg", Role: "original"}}}}}}}
}
func TestNormalizedContractRejectsUnsupportedAndAmbiguousInput(t *testing.T) {
	m := testManifest()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(string(data)); err != nil {
		t.Fatal(err)
	}
	cases := []func(*Manifest){
		func(m *Manifest) { m.Format = "apple-photos" },
		func(m *Manifest) { m.Library = "not-stable" },
		func(m *Manifest) { m.Snapshot = "" },
		func(m *Manifest) { m.Assets = append(m.Assets, m.Assets[0]) },
		func(m *Manifest) { m.Assets[0].Versions[0].Resources[0].Path = "../outside" },
		func(m *Manifest) { m.Assets[0].Versions[0].Resources[0].Availability = "probably-local" },
		func(m *Manifest) { m.Assets[0].Versions[0].Resources[0].Availability = "present" },
		func(m *Manifest) { m.Assets[0].Versions[0].Resources[0].Format = "mov" },
		func(m *Manifest) { m.Assets[0].Versions[0].Resources[0].ReuseFile = "1" },
		func(m *Manifest) {
			m.Assets[0].Fields = []Field{{Name: "tags", Value: json.RawMessage(`[]`)}, {Name: "tags", Value: json.RawMessage(`[]`)}}
		},
		func(m *Manifest) {
			m.Albums = []Album{{ID: "a", Parent: "b", Name: "cycle", Kind: "folder"}, {ID: "b", Parent: "a", Name: "cycle", Kind: "folder"}}
		},
	}
	for i, mutate := range cases {
		m := testManifest()
		mutate(&m)
		if err := m.Validate(); err == nil {
			t.Fatal("invalid contract accepted", i)
		}
	}
	for _, bad := range []string{string(data) + ` {}`, strings.Replace(string(data), `"format":`, `"unexpected":1,"format":`, 1), strings.Repeat(" ", (768<<10)+1)} {
		if _, err := Decode(bad); err == nil {
			t.Fatal("invalid JSON boundary accepted")
		}
	}
}
