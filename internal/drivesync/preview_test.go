package drivesync

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestThreeWayClassification(t *testing.T) {
	t.Parallel()
	base := &Baseline{Path: "Photos/a.jpg", Hash: "old", MetadataHash: "metadata", RemoteName: "a.jpg"}
	copyB := func(h, m string) *Baseline { b := *base; b.Hash = h; b.MetadataHash = m; return &b }
	tests := []struct {
		name                string
		local, remote, base *Baseline
		want                string
	}{
		{"first local", copyB("old", "metadata"), nil, nil, "local_added"},
		{"first remote", nil, copyB("old", "metadata"), nil, "remote_added"},
		{"first divergence", copyB("local", "metadata"), copyB("remote", "metadata"), nil, "conflict"},
		{"same", copyB("old", "metadata"), copyB("old", "metadata"), base, "in_sync"},
		{"local payload", copyB("local", "metadata"), copyB("old", "metadata"), base, "local_changed"},
		{"remote metadata", copyB("old", "metadata"), copyB("old", "changed"), base, "remote_changed"},
		{"both disjoint", copyB("local", "metadata"), copyB("old", "changed"), base, "conflict"},
		{"missing remote", copyB("old", "metadata"), nil, base, "remote_missing"},
		{"missing local", nil, copyB("old", "metadata"), base, "local_missing"},
		{"both absent", nil, nil, base, "missing_both"},
		{"verified tombstone", nil, nil, &Baseline{Tombstone: true}, "tombstone_verified"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.local, tt.remote, tt.base); got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
	local := *base
	local.Path = "Photos/new.jpg"
	if got := Classify(&local, base, base); got != "local_renamed" {
		t.Fatal(got)
	}
	remote := *base
	remote.RemoteName = "remote.jpg"
	if got := Classify(base, &remote, base); got != "remote_renamed" {
		t.Fatal(got)
	}
}
func TestMaliciousManifestRejected(t *testing.T) {
	t.Parallel()
	valid := Manifest{Version: 1, Namespace: "library", SelectionID: "selection", Generation: 1, Items: []ManifestItem{{Key: "file:1", Path: "Photos/a.jpg", RemoteID: "remote", SHA256: strings.Repeat("a", 64), Bytes: 1}}}
	tests := []struct {
		name   string
		mutate func(*Manifest)
	}{
		{"traversal", func(m *Manifest) { m.Items[0].Path = "../outside.jpg" }},
		{"absolute", func(m *Manifest) { m.Items[0].Path = "/outside.jpg" }},
		{"database", func(m *Manifest) { m.Items[0].Path = "catalog.sqlite" }},
		{"recovery", func(m *Manifest) { m.Items[0].Path = ".piclib-recovery/a.jpg" }},
		{"duplicate identity", func(m *Manifest) { m.Items = append(m.Items, m.Items[0]) }},
		{"duplicate folded path", func(m *Manifest) {
			v := m.Items[0]
			v.Key = "other"
			v.RemoteID = "other"
			v.Path = "photos/A.JPG"
			m.Items = append(m.Items, v)
		}},
		{"future version", func(m *Manifest) { m.Version = 99 }},
		{"account namespace", func(m *Manifest) { m.Namespace = "other" }},
		{"invalid hash", func(m *Manifest) { m.Items[0].SHA256 = strings.Repeat("z", 64) }},
		{"secret-shaped field", func(m *Manifest) {
			m.Items[0].Metadata.Comments = []SyncComment{{ID: "c", Source: "text", Format: "html", Author: "name"}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			copy := valid
			copy.Items = append([]ManifestItem{}, valid.Items...)
			tt.mutate(&copy)
			data, _ := json.Marshal(copy)
			if _, err := decodeManifest(data, "library", "selection"); err == nil {
				t.Fatal("malicious manifest accepted")
			}
		})
	}
	data, _ := json.Marshal(valid)
	if _, err := decodeManifest(append(data, []byte(` {}`)...), "library", "selection"); err == nil {
		t.Fatal("trailing data accepted")
	}
}
