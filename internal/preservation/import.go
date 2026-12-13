package preservation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/source"
)

func freshDestination(name string) (string, error) {
	absolute, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(absolute))
	if err != nil {
		return "", err
	}
	absolute = filepath.Join(parent, filepath.Base(absolute))
	if _, err := os.Lstat(absolute); !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("restore requires a new nonexistent destination")
	}
	return absolute, nil
}
func RestorePortable(ctx context.Context, input io.Reader, library, originals string, options RestoreOptions) (out Manifest, result error) {
	library, err := freshDestination(library)
	if err != nil {
		return out, err
	}
	originals, err = freshDestination(originals)
	if err != nil {
		return out, err
	}
	if library == originals || strings.HasPrefix(library, originals+string(os.PathSeparator)) || strings.HasPrefix(originals, library+string(os.PathSeparator)) {
		return out, fmt.Errorf("portable originals and private library must be separate non-overlapping destinations")
	}
	stage, err := os.MkdirTemp(filepath.Dir(library), ".piclib-portable-")
	if err != nil {
		return out, err
	}
	defer func() { result = errors.Join(result, os.RemoveAll(stage)) }()
	manifest, err := unpackArchive(ctx, input, stage)
	if err != nil {
		return out, err
	}
	if manifest.Format != "piclib-portable-v1" || manifest.Biometrics || len(manifest.Portable) == 0 {
		return out, fmt.Errorf("portable archive without biometrics required")
	}
	graph, err := catalog.DecodePortable(bytes.NewReader(manifest.Portable))
	if err != nil {
		return out, err
	}
	if manifest.Library != graph.LibraryUUID || manifest.Schema != graph.SchemaVersion {
		return out, fmt.Errorf("portable graph identity/schema differs from manifest")
	}
	if options.Library != "" && options.Library != graph.LibraryUUID {
		return out, fmt.Errorf("retained watermark belongs to a different library")
	}
	expectedWater := catalog.HighWater{Photos: graph.Counters.Photos, Versions: graph.Counters.Versions, Representations: graph.Counters.Representations, FileInstances: graph.Counters.Files}
	if manifest.HighWater != expectedWater {
		return out, fmt.Errorf("portable counter manifest differs from graph")
	}
	members := map[string]Member{}
	for _, member := range manifest.Members {
		members[member.Name] = member
	}
	consumed := map[string]bool{}
	payloadFiles := map[catalog.ID]catalog.PortableFile{}
	for _, file := range graph.Files {
		if !file.Payload {
			continue
		}
		member, ok := members[file.PayloadName]
		if !ok || member.SHA256 != file.SHA256 || member.Bytes != file.SizeBytes {
			return out, fmt.Errorf("portable file payload differs from verified inventory")
		}
		consumed[file.PayloadName] = true
		payloadFiles[file.ID] = file
	}
	sidecars := map[catalog.ID]Member{}
	for _, sidecar := range manifest.Sidecars {
		if _, ok := payloadFiles[sidecar.File]; !ok {
			return out, fmt.Errorf("sidecar references an omitted file")
		}
		member, ok := members[sidecar.Member]
		if !ok || sidecar.Member != "sidecars/"+string(sidecar.File)+".xmp" || member.Bytes > 4<<20 {
			return out, fmt.Errorf("invalid portable sidecar inventory")
		}
		if _, duplicate := sidecars[sidecar.File]; duplicate {
			return out, fmt.Errorf("duplicate portable sidecar")
		}
		sidecars[sidecar.File] = member
		consumed[member.Name] = true
	}
	if len(consumed) != len(members) {
		return out, fmt.Errorf("portable archive includes unreferenced components")
	}
	originalStage, err := os.MkdirTemp(filepath.Dir(originals), ".piclib-originals-")
	if err != nil {
		return out, err
	}
	defer func() {
		if originalStage != "" {
			result = errors.Join(result, os.RemoveAll(originalStage))
		}
	}()
	stageRoot, err := source.PrivateRoot(stage)
	if err != nil {
		return out, err
	}
	bindings := map[catalog.ID]catalog.PortableFileBinding{}
	for _, root := range graph.Roots {
		if err := os.Mkdir(filepath.Join(originalStage, "root-"+string(root.ID)), 0700); err != nil {
			return out, err
		}
	}
	for _, file := range graph.Files {
		if !file.Payload {
			continue
		}
		rootName := "root-" + string(file.RootID)
		rootDir := filepath.Join(originalStage, rootName)
		name := path.Base(file.PayloadName)
		signature, err := stageRoot.Inspect(file.PayloadName)
		if err != nil {
			return out, err
		}
		in := exportSource{Root: catalog.AuthorizedRoot{Source: stageRoot}, Path: file.PayloadName, Signature: signature, Member: members[file.PayloadName]}
		in.Member.Name = rootName + "/" + name
		if err := copyExportSource(ctx, originalStage, in, nil); err != nil {
			return out, err
		}
		freshRoot, err := source.PrivateRoot(rootDir)
		if err != nil {
			return out, err
		}
		sig, err := freshRoot.Inspect(name)
		if err != nil {
			return out, err
		}
		freshRoot.Path = filepath.Join(originals, rootName)
		bindings[file.ID] = catalog.PortableFileBinding{Root: freshRoot, Signature: sig, SHA256: file.SHA256, RelativePath: name, SourceRevision: scanning.SourceRevision(catalog.ObservedFile{Signature: sig, SHA256: file.SHA256}), FreshFaceBasis: false}
		if member, ok := sidecars[file.ID]; ok {
			sig, err := stageRoot.Inspect(member.Name)
			if err != nil {
				return out, err
			}
			in := exportSource{Root: catalog.AuthorizedRoot{Source: stageRoot}, Path: member.Name, Signature: sig, Member: member}
			in.Member.Name = rootName + "/" + name + ".xmp"
			if err := copyExportSource(ctx, originalStage, in, nil); err != nil {
				return out, err
			}
		}
	}
	catalogStage, err := os.MkdirTemp(filepath.Dir(library), ".piclib-catalog-")
	if err != nil {
		return out, err
	}
	defer func() {
		if catalogStage != "" {
			result = errors.Join(result, os.RemoveAll(catalogStage))
		}
	}()
	store, err := catalog.Open(ctx, catalogStage)
	if err != nil {
		return out, err
	}
	closed := false
	defer func() {
		if !closed {
			result = errors.Join(result, store.Close())
		}
	}()
	if err := store.ImportPortable(ctx, graph, catalog.PortableImportOptions{MissingRootPath: originals, Bindings: bindings}); err != nil {
		return out, err
	}
	if err := store.ReconcileCounters(ctx, options.HighWater); err != nil {
		return out, err
	}
	if err := store.Close(); err != nil {
		closed = true
		return out, err
	}
	closed = true
	if err := publishPath(originalStage, originals); err != nil {
		return out, err
	}
	originalStage = ""
	if err := publishPath(catalogStage, library); err != nil {
		return out, fmt.Errorf("verified originals retained at %s; catalog publication failed: %w", originals, err)
	}
	catalogStage = ""
	manifest.Warnings = append(manifest.Warnings, "Imported physical originals and sidecars are verified unchanged copies. Source permissions and AI were not imported; authorize and rescan the new root-ID directories explicitly. Imported faces remain stale until freshly rebased. Originals publication precedes catalog publication; if the latter fails, verified originals are retained, never deleted.")
	return manifest, nil
}
