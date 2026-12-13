// Package migration defines the adapter-independent preservation boundary.
// It does not interpret any Apple database schema.
package migration

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/source"
)

const Format = "piclib-normalized-v1"

type Field struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
}
type Resource struct {
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	Availability string          `json:"availability"`
	Root         string          `json:"root"`
	Path         string          `json:"path"`
	SHA256       string          `json:"sha256"`
	Format       string          `json:"format"`
	Role         string          `json:"role"`
	ReuseFile    string          `json:"reuseFile"`
	Preserved    json.RawMessage `json:"preserved,omitempty"`
}
type Version struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Fields    []Field         `json:"fields"`
	Resources []Resource      `json:"resources"`
	Preserved json.RawMessage `json:"preserved,omitempty"`
}
type Asset struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Fields    []Field         `json:"fields"`
	Versions  []Version       `json:"versions"`
	Preserved json.RawMessage `json:"preserved,omitempty"`
}
type Album struct {
	ID        string          `json:"id"`
	Parent    string          `json:"parent"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	Assets    []string        `json:"assets"`
	Preserved json.RawMessage `json:"preserved,omitempty"`
}
type Manifest struct {
	Format      string          `json:"format"`
	Library     string          `json:"library"`
	Application string          `json:"application"`
	Schema      string          `json:"schema"`
	Snapshot    string          `json:"snapshot"`
	Assets      []Asset         `json:"assets"`
	Albums      []Album         `json:"albums"`
	Preserved   json.RawMessage `json:"preserved,omitempty"`
}

func Decode(data string) (Manifest, error) {
	var m Manifest
	if !utf8.ValidString(data) || len(data) > 768<<10 {
		return m, fmt.Errorf("normalized manifest exceeds 768 KiB or is not UTF-8")
	}
	d := json.NewDecoder(strings.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return m, err
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return m, fmt.Errorf("exactly one manifest required")
	}
	return m, m.Validate()
}
func text(s string, n int) bool {
	return utf8.ValidString(s) && len(s) <= n && !strings.ContainsRune(s, 0)
}
func Hash(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func (m Manifest) Validate() error {
	id, err := uuid.Parse(m.Library)
	if m.Format != Format {
		return fmt.Errorf("unsupported adapter format; Apple schema adapters remain unverified")
	}
	if err != nil || id.String() != m.Library || !Hash(m.Snapshot) || m.Application == "" || !text(m.Application, 128) || m.Schema == "" || !text(m.Schema, 128) {
		return fmt.Errorf("stable library UUID, schema and snapshot SHA-256 required")
	}
	if len(m.Assets) < 1 || len(m.Assets) > 100 || len(m.Albums) > 100 {
		return fmt.Errorf("manifest requires 1-100 assets and at most 100 albums")
	}
	seen := map[string]bool{}
	check := func(kind, id string) error {
		key := kind + ":" + id
		if id == "" || !text(id, 256) || seen[key] {
			return fmt.Errorf("empty, duplicate or invalid %s source ID", kind)
		}
		seen[key] = true
		return nil
	}
	fields, resources, versions := 0, 0, 0
	checkFields := func(input []Field) error {
		names := map[string]bool{}
		for _, f := range input {
			fields++
			if f.Name == "" || !text(f.Name, 128) || names[f.Name] || len(f.Value) > 65536 || !utf8.Valid(f.Value) || !json.Valid(f.Value) {
				return fmt.Errorf("invalid or duplicate normalized metadata")
			}
			names[f.Name] = true
			if f.Name == "description" {
				return fmt.Errorf("use the asset title rather than a description field")
			}
		}
		return nil
	}
	for _, a := range m.Assets {
		if err := check("asset", a.ID); err != nil {
			return err
		}
		if !text(a.Title, 2048) || len(a.Versions) == 0 {
			return fmt.Errorf("valid asset title and at least one version required")
		}
		if err := checkFields(a.Fields); err != nil {
			return err
		}
		for _, v := range a.Versions {
			versions++
			if err := check("version", v.ID); err != nil {
				return err
			}
			if !text(v.Title, 2048) {
				return fmt.Errorf("invalid version title")
			}
			if err := checkFields(v.Fields); err != nil {
				return err
			}
			for _, r := range v.Resources {
				resources++
				if err := check("resource", r.ID); err != nil {
					return err
				}
				if r.Kind != "media" && r.Kind != "artifact" && r.Kind != "companion" {
					return fmt.Errorf("unknown resource kind")
				}
				switch r.Availability {
				case "present", "missing", "cloud_only", "unresolved_reference", "unsupported":
				default:
					return fmt.Errorf("unknown resource availability")
				}
				if r.Path != "" {
					if err := source.Relative(r.Path); err != nil {
						return err
					}
				}
				if r.Availability == "present" && (r.Root == "" || r.Path == "" || !Hash(r.SHA256)) {
					return fmt.Errorf("present resources require authorized root, relative path and expected SHA-256")
				}
				if r.SHA256 != "" && !Hash(r.SHA256) {
					return fmt.Errorf("invalid expected resource SHA-256")
				}
				if r.Kind == "media" {
					if !strings.Contains("|jpeg|png|tiff|orf|", "|"+r.Format+"|") || r.Format == "" {
						return fmt.Errorf("unsupported media format; preserve unsupported media as an artifact")
					}
					if r.Role != "original" && r.Role != "raw" && r.Role != "rendered" && r.Role != "preview" {
						return fmt.Errorf("invalid media role")
					}
				}
				if r.ReuseFile != "" && (r.Kind != "media" || r.Availability != "present" || len(a.Versions) != 1 || len(v.Resources) != 1) {
					return fmt.Errorf("explicit reuse requires a single-version single-media asset")
				}
			}
		}
	}
	if resources > 200 || versions > 200 || fields > 512 {
		return fmt.Errorf("manifest exceeds 200 resources/versions or 512 metadata fields; split into batches")
	}
	for _, a := range m.Albums {
		if err := check("album", a.ID); err != nil {
			return err
		}
		if a.Name == "" || !text(a.Name, 256) || (a.Kind != "folder" && a.Kind != "manual") || len(a.Assets) > 100 {
			return fmt.Errorf("invalid normalized album")
		}
		if a.Parent != "" && !seen["folder:"+a.Parent] {
			return fmt.Errorf("album parents must be preceding folders")
		}
		if a.Kind == "folder" {
			seen["folder:"+a.ID] = true
			if len(a.Assets) != 0 {
				return fmt.Errorf("folder cannot contain photo memberships")
			}
		}
		members := map[string]bool{}
		for _, id := range a.Assets {
			if !seen["asset:"+id] || members[id] {
				return fmt.Errorf("invalid or duplicate album member")
			}
			members[id] = true
		}
	}
	return nil
}

func Canonical(value json.RawMessage) (string, error) {
	d := json.NewDecoder(bytes.NewReader(value))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return "", err
	}
	data, err := json.Marshal(v)
	return string(data), err
}
