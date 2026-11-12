// Package apple inspects explicitly selected closed copies without opening source catalogs in SQLite.
package apple

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type ResourceGroup struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

var ErrUnsupported = errors.New("Apple metadata compatibility is unverified; no import is permitted")

type PropertyList struct {
	Path   string `json:"path"`
	Format string `json:"formatHint"`
	SHA256 string `json:"sha256"`
}
type Coverage struct {
	Field  string `json:"field"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}
type Report struct {
	FormatVersion       int                      `json:"formatVersion"`
	Status              string                   `json:"status"`
	SourceType          string                   `json:"sourceType"`
	Identity            *string                  `json:"libraryIdentity"`
	ApplicationVersion  *string                  `json:"applicationVersion"`
	ExpectedAssets      *int64                   `json:"expectedAssets"`
	RequiredImportBytes *int64                   `json:"requiredImportBytes"`
	SourceFiles         int                      `json:"sourceFiles"`
	SourceBytes         int64                    `json:"sourceBytes"`
	InventorySHA256     string                   `json:"inventorySHA256"`
	SourceUnchanged     bool                     `json:"sourceUnchanged"`
	Resources           map[string]ResourceGroup `json:"resources"`
	Catalogs            []Catalog                `json:"catalogs"`
	PropertyLists       []PropertyList           `json:"propertyLists"`
	Coverage            []Coverage               `json:"coverage"`
	Findings            []string                 `json:"findings"`
}

func contained(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Inspect requires a user-declared closed copy; live source databases are never opened.
func Inspect(ctx context.Context, source string, closedCopy bool) (report Report, result error) {
	return inspect(ctx, source, closedCopy, nil)
}

// WriteReport refuses output files that alias an entry in the selected source.
func WriteReport(ctx context.Context, source string, closedCopy bool, output *os.File) error {
	if output == nil {
		return fmt.Errorf("inspection report requires an output file or pipe")
	}
	info, err := output.Stat()
	if err != nil {
		return err
	}
	report, err := inspect(ctx, source, closedCopy, info)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(output).Encode(report); err != nil {
		return err
	}
	return ErrUnsupported
}

func inspect(ctx context.Context, source string, closedCopy bool, output os.FileInfo) (report Report, result error) {
	if !closedCopy {
		return Report{}, fmt.Errorf("inspection requires an explicitly confirmed closed copy; quit Photos/Aperture and copy the complete package, including WAL files")
	}
	absolute, err := filepath.Abs(source)
	if err != nil {
		return Report{}, err
	}
	initial, err := os.Lstat(absolute)
	if err != nil {
		return Report{}, fmt.Errorf("read selected package (check macOS Files and Folders permissions): %w", err)
	}
	if !initial.IsDir() || initial.Mode()&os.ModeSymlink != 0 {
		return Report{}, fmt.Errorf("selected source must be a regular directory, not a symlink or archive")
	}
	if err := sourceAvailable(initial); err != nil {
		return Report{}, err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return Report{}, err
	}
	tempRoot, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return Report{}, err
	}
	if contained(resolved, tempRoot) {
		return Report{}, fmt.Errorf("temporary directory is inside source; choose a TMPDIR outside the Apple package")
	}
	root, err := os.OpenRoot(resolved)
	if err != nil {
		return Report{}, err
	}
	defer func() {
		result = errors.Join(result, root.Close())
		if result != nil {
			report = Report{}
		}
	}()
	info, err := root.Lstat(".")
	if err != nil || !unchanged(initial, info) {
		return Report{}, errors.Join(fmt.Errorf("selected package root changed"), err)
	}
	before, total, err := inventory(ctx, root)
	if err != nil {
		return Report{}, err
	}
	if output != nil && output.Mode().IsRegular() {
		for _, e := range before {
			if os.SameFile(e.info, output) {
				return Report{}, fmt.Errorf("report output aliases a source file; redirect outside the package (shell redirection may already have modified its target)")
			}
		}
	}
	stage, err := os.MkdirTemp(tempRoot, "piclib-apple-inspect-")
	if err != nil {
		return Report{}, err
	}
	defer func() {
		result = errors.Join(result, os.RemoveAll(stage))
		if result != nil {
			report = Report{}
		}
	}()
	report = Report{FormatVersion: 1, Status: "unrecognized-package", SourceType: "unidentified", SourceBytes: total, Resources: map[string]ResourceGroup{}, Catalogs: []Catalog{}, PropertyLists: []PropertyList{}, Coverage: []Coverage{}, Findings: []string{}}
	var stagedBytes int64
	byName := make(map[string]entry, len(before))
	for _, e := range before {
		byName[e.name] = e
		if e.info.IsDir() {
			continue
		}
		report.SourceFiles++
		g := report.Resources[group(e.name)]
		g.Files++
		g.Bytes += e.info.Size()
		report.Resources[group(e.name)] = g
		if strings.HasSuffix(strings.ToLower(e.name), ".plist") {
			format := "unrecognized"
			if bytes.HasPrefix(e.prefix, []byte("bplist00")) {
				format = "binary"
			}
			if bytes.HasPrefix(bytes.TrimSpace(e.prefix), []byte("<?xml")) || bytes.HasPrefix(bytes.TrimSpace(e.prefix), []byte("<plist")) {
				format = "xml"
			}
			report.PropertyLists = append(report.PropertyLists, PropertyList{Path: e.name, Format: format, SHA256: e.hash})
		}
	}
	for _, e := range before {
		if e.info.IsDir() {
			continue
		}
		isSQLite := bytes.HasPrefix(e.prefix, []byte("SQLite format 3\x00"))
		extension := strings.ToLower(filepath.Ext(e.name))
		if !isSQLite && extension != ".sqlite" && extension != ".apdb" && extension != ".db" {
			continue
		}
		if len(report.Catalogs) >= maxCatalogs {
			return Report{}, fmt.Errorf("package exceeds %d-catalog budget", maxCatalogs)
		}
		if !isSQLite {
			report.Catalogs = append(report.Catalogs, Catalog{Path: e.name, Status: "unsupported-format", SHA256: e.hash, Tables: []Table{}})
			continue
		}
		if journal, ok := byName[e.name+"-journal"]; ok && journal.info.Size() > 0 {
			return Report{}, fmt.Errorf("catalog %q has a rollback journal; close/recover it in the source application before copying, never repair it in Piclib", e.name)
		}
		destination := filepath.Join(stage, fmt.Sprintf("catalog-%02d.sqlite", len(report.Catalogs)))
		stagedBytes += e.info.Size()
		if wal, ok := byName[e.name+"-wal"]; ok {
			stagedBytes += wal.info.Size()
		}
		if stagedBytes > 2<<30 {
			return Report{}, fmt.Errorf("catalog snapshots exceed 2 GiB aggregate staging budget")
		}
		if err := copyVerified(ctx, root, e, destination); err != nil {
			return Report{}, err
		}
		wal, hasWAL := byName[e.name+"-wal"]
		if hasWAL {
			if wal.info.IsDir() {
				return Report{}, fmt.Errorf("catalog WAL path %q is a directory, not a regular file", wal.name)
			}
			if err := copyVerified(ctx, root, wal, destination+"-wal"); err != nil {
				return Report{}, err
			}
			if err := validateWAL(ctx, destination, destination+"-wal"); err != nil {
				return Report{}, fmt.Errorf("unsafe WAL for %q: %w", e.name, err)
			}
		}
		catalog, err := inspectCatalog(ctx, destination)
		if err != nil {
			return Report{}, fmt.Errorf("inspect isolated catalog %q: %w", e.name, err)
		}
		catalog.Path, catalog.SHA256, catalog.WALIncluded = e.name, e.hash, hasWAL
		if hasWAL {
			catalog.WALSHA256 = wal.hash
		}
		report.Catalogs = append(report.Catalogs, catalog)
	}
	hasResources := len(report.Resources) > 0 && (report.Resources["masters"].Files > 0 || report.Resources["originals"].Files > 0 || report.Resources["resources"].Files > 0)
	if len(report.Catalogs) > 0 {
		report.Status = "unsupported-schema"
	} else if hasResources {
		report.Status = "incomplete-package"
	}
	for _, catalog := range report.Catalogs {
		if catalog.Status == "unsupported-format" {
			report.Status = "unsupported-catalog-format"
		}
	}
	for _, e := range before {
		if strings.HasSuffix(e.name, "-wal") {
			main, ok := byName[strings.TrimSuffix(e.name, "-wal")]
			if !ok || !bytes.HasPrefix(main.prefix, []byte("SQLite format 3\x00")) {
				report.Findings = append(report.Findings, "Orphan/unrecognized WAL found; no catalog can be reconstructed from WAL alone")
			}
		}
	}
	extension := strings.ToLower(filepath.Ext(absolute))
	if extension == ".photoslibrary" {
		report.Findings = append(report.Findings, "Photos package extension is a discovery hint, not proof of a tested catalog schema")
	}
	if extension == ".aplibrary" || extension == ".migratedaplibrary" {
		report.Findings = append(report.Findings, "Aperture package extension is a discovery hint, not proof of a tested catalog schema")
	}
	if len(report.Catalogs) == 0 {
		report.Findings = append(report.Findings, "No SQLite catalog signature found; image/resource files do not establish library asset counts or metadata compatibility")
	}
	report.Findings = append(report.Findings, "No real Apple schema adapter has been verified; metadata migration is blocked, and no files were imported")
	report.Findings = append(report.Findings, "Plist formats and resource file counts are structural facts only; plist values, aliases, referenced roots, cloud-only assets and edit relationships are not interpreted")
	report.Findings = append(report.Findings, "Inspection hashes regular file bytes and entry metadata twice, not extended attributes; it cannot prove that a previously copied package was complete or that a declared closed source was historically consistent")
	for _, field := range []string{"library-identity", "application-version", "asset-counts", "original-availability", "versions-and-edits", "albums-and-ordering", "captions-keywords-ratings", "people-and-faces", "locations-and-dates", "referenced-originals", "cloud-only-originals", "raw-jpeg-and-live-photo-pairs", "trash", "required-import-space"} {
		report.Coverage = append(report.Coverage, Coverage{Field: field, Status: "unverified", Reason: "Requires a complete consented catalog and a fixture-tested schema adapter"})
	}
	after, _, err := inventory(ctx, root)
	if err != nil {
		return Report{}, err
	}
	if err := compare(before, after); err != nil {
		return Report{}, err
	}
	final, err := os.Lstat(absolute)
	if err != nil || !unchanged(initial, final) {
		return Report{}, errors.Join(fmt.Errorf("selected package root changed during inspection"), err)
	}
	report.SourceUnchanged, report.InventorySHA256 = true, digest(before)
	return report, nil
}

func copyVerified(ctx context.Context, root *os.Root, e entry, destination string) (result error) {
	if e.info.Size() > maxCatalogBytes {
		return fmt.Errorf("catalog/WAL %q exceeds %d-byte snapshot budget", e.name, maxCatalogBytes)
	}
	source, err := openSource(root, e.name, e.info)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, source.Close()) }()
	target, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, target.Close()) }()
	hash := sha256.New()
	n, err := stream(ctx, source, io.MultiWriter(target, hash), maxCatalogBytes)
	if err != nil {
		return err
	}
	if n != e.info.Size() || hex.EncodeToString(hash.Sum(nil)) != e.hash {
		return fmt.Errorf("catalog/WAL changed while staging %q; retry with a closed copy", e.name)
	}
	return target.Sync()
}
