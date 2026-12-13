package preservation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/source"
)

const ExportKind = "portable-export-v1"
const maxRunBytes = 64 << 20

type ExportOptions struct {
	ID                      string
	Catalog                 catalog.PortableExportOptions
	OriginalMetadataConsent bool
	Sidecars                bool
}
type exportSource struct {
	File      catalog.ID
	Root      catalog.AuthorizedRoot
	Path      string
	Signature source.Signature
	Member    Member
}
type exportRun struct {
	ID       string
	Intent   string
	Options  ExportOptions
	Graph    *catalog.PortableGraph
	Sources  []exportSource
	Sidecars []PortableSidecar
	Jobs     []catalog.ID
}
type ExportStatus struct {
	ID       string
	State    string
	Jobs     []catalog.Job
	Warnings []string
	Manifest *Manifest
}

func (s *Service) exportDirectory(id string) (string, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return "", catalog.ErrInvariant
	}
	return filepath.Join(s.Library, "preservation", "export-"+id), nil
}
func saveRun(directory string, run exportRun) (result error) {
	data, err := json.Marshal(run)
	if err != nil {
		return err
	}
	if len(data) > maxRunBytes {
		return fmt.Errorf("%w: export run budget exceeded", catalog.ErrInvariant)
	}
	file, err := os.CreateTemp(directory, ".run-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.Remove(file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	// Only the application-owned run manifest is replaced; media publications
	// always use exclusive publication and are verified before reuse.
	if err := os.Rename(file.Name(), filepath.Join(directory, "run.json")); err != nil {
		return err
	}
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
func loadRun(directory string) (out exportRun, result error) {
	file, err := os.Open(filepath.Join(directory, "run.json"))
	if err != nil {
		return out, err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return out, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > maxRunBytes {
		return out, fmt.Errorf("unsafe export run manifest")
	}
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil {
		return out, err
	}
	if out.Graph == nil {
		return out, catalog.ErrInvariant
	}
	if err := out.Graph.Validate(); err != nil {
		return out, err
	}
	return out, nil
}
func (s *Service) StartExport(ctx context.Context, options ExportOptions) (out ExportStatus, err error) {
	if !options.OriginalMetadataConsent {
		return out, fmt.Errorf("%w: unchanged original/sidecar bytes can contain GPS, people or other private metadata; explicit disclosure consent required", catalog.ErrInvariant)
	}
	directory, err := s.exportDirectory(options.ID)
	if err != nil {
		return out, err
	}
	encoded, err := json.Marshal(options)
	if err != nil {
		return out, err
	}
	intentSum := sha256.Sum256(encoded)
	intent := hex.EncodeToString(intentSum[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := loadRun(directory)
	if err == nil {
		if run.ID != options.ID || run.Intent != intent {
			return out, catalog.ErrConflict
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return out, err
	} else {
		artifacts, err := s.Artifacts()
		if err != nil {
			return out, err
		}
		if len(artifacts.Exports) >= 16 {
			return out, fmt.Errorf("%w: retain at most 16 export runs; download and explicitly delete an older settled run first", catalog.ErrInvariant)
		}
		graph, err := s.Store.ExportPortable(ctx, options.Catalog)
		if err != nil {
			return out, err
		}
		run = exportRun{ID: options.ID, Intent: intent, Graph: graph, Sources: []exportSource{}, Sidecars: []PortableSidecar{}, Jobs: []catalog.ID{}}
		graph.Omissions = append(graph.Omissions, "Catalog privacy filtering does not sanitize unchanged original or sidecar bytes; explicit original-metadata disclosure consent was given. No previews are substituted.")
		for i := range graph.Files {
			f := &graph.Files[i]
			if !f.Payload {
				continue
			}
			observed, err := s.Store.ObservedFile(ctx, f.ID)
			if err != nil {
				return out, err
			}
			if observed.SHA256 != f.SHA256 || observed.SizeBytes != f.SizeBytes || observed.Revision != f.Revision {
				return out, catalog.ErrConflict
			}
			grant, err := s.Store.AuthorizedRoot(ctx, f.RootID)
			if errors.Is(err, catalog.ErrNotFound) || errors.Is(err, catalog.ErrConflict) || err == nil && !grant.Active {
				f.Payload = false
				f.Missing = "unavailable"
				graph.Omissions = append(graph.Omissions, "File "+string(f.ID)+" has no active read grant; its descriptor is retained as unavailable.")
				continue
			}
			if err != nil {
				return out, err
			}
			current, lookup := grant.Source.Inspect(observed.RelativePath)
			if errors.Is(lookup, os.ErrNotExist) {
				f.Payload = false
				f.Missing = "unavailable"
				graph.Omissions = append(graph.Omissions, "File "+string(f.ID)+" is physically missing; no preview was substituted.")
				continue
			}
			if lookup != nil {
				return out, lookup
			}
			if !source.Matches(current, observed.Signature) {
				return out, fmt.Errorf("%w: source changed before export; rescan and create a fresh export", catalog.ErrConflict)
			}
			run.Sources = append(run.Sources, exportSource{File: f.ID, Root: grant, Path: observed.RelativePath, Signature: observed.Signature, Member: Member{Name: f.PayloadName, Bytes: f.SizeBytes, SHA256: f.SHA256}})
			if options.Sidecars {
				sidecar, issues, err := grant.Source.PlanSidecars(ctx, observed.RelativePath)
				if err != nil {
					return out, err
				}
				for _, issue := range issues {
					graph.Omissions = append(graph.Omissions, "File "+string(f.ID)+": "+issue)
				}
				if sidecar != nil {
					if sidecar.Signature.Size > 4<<20 {
						return out, fmt.Errorf("%w: sidecar exceeds 4 MiB export budget", catalog.ErrInvariant)
					}
					verified, err := (&source.Verifier{}).Verify(ctx, grant.Source, sidecar.Path, sidecar.Signature, nil)
					if err != nil {
						return out, err
					}
					name := "sidecars/" + string(f.ID) + ".xmp"
					run.Sources = append(run.Sources, exportSource{File: f.ID, Root: grant, Path: sidecar.Path, Signature: sidecar.Signature, Member: Member{Name: name, Bytes: verified.Bytes, SHA256: verified.SHA256}})
					run.Sidecars = append(run.Sidecars, PortableSidecar{File: f.ID, Member: name})
				}
			}
		}
		if len(run.Sources) > MaxMembers {
			return out, fmt.Errorf("%w: export component budget exceeded", catalog.ErrInvariant)
		}
		if err := graph.Validate(); err != nil {
			return out, err
		}
		revision, err := s.Store.CatalogRevision(ctx)
		if err != nil {
			return out, err
		}
		if revision != graph.CatalogRevision {
			return out, catalog.ErrConflict
		}
		if err := privateDirectory(filepath.Dir(directory)); err != nil {
			return out, err
		}
		stage, err := os.MkdirTemp(filepath.Dir(directory), ".export-"+options.ID+"-")
		if err != nil {
			return out, err
		}
		defer func() { err = errors.Join(err, os.RemoveAll(stage)) }()
		run.Options = options
		if err := saveRun(stage, run); err != nil {
			return out, err
		}
		if err := publishPath(stage, directory); err != nil {
			return out, err
		}
	}
	roots := map[catalog.ID]catalog.AuthorizedRoot{}
	for _, input := range run.Sources {
		roots[input.Root.ID] = input.Root
	}
	rootIDs := make([]catalog.ID, 0, len(roots))
	for id := range roots {
		rootIDs = append(rootIDs, id)
	}
	slices.Sort(rootIDs)
	for _, id := range rootIDs {
		root := roots[id]
		items := []catalog.JobItem{}
		for i, input := range run.Sources {
			if input.Root.ID == id {
				items = append(items, catalog.JobItem{Path: run.ID + "/" + strconv.Itoa(i), Signature: input.Signature})
			}
		}
		for start := 0; start < len(items); start += 200 {
			end := min(start+200, len(items))
			job, err := s.Store.CreateJob(ctx, catalog.Job{Key: "export:" + run.ID + ":" + string(id) + ":" + strconv.Itoa(start/200), Intent: run.Intent, Kind: ExportKind, Pool: "io", RootID: id, RootRevision: root.Revision}, items[start:end])
			if err != nil {
				return out, err
			}
			if !slices.Contains(run.Jobs, job) {
				run.Jobs = append(run.Jobs, job)
			}
			if err := saveRun(directory, run); err != nil {
				return out, err
			}
		}
	}
	if len(run.Sources) == 0 {
		if err := s.finalizeExport(ctx, directory, run); err != nil {
			return out, err
		}
	}
	return s.exportStatus(ctx, directory, run)
}
func (s *Service) ExportHandler() jobs.Handler {
	return jobs.Handler{Kind: ExportKind, Pool: "io", Timeout: 2 * time.Hour, Run: func(ctx context.Context, root source.Root, item catalog.JobItem, progress func(int64) error) (source.Result, error) {
		parts := strings.Split(item.Path, "/")
		if len(parts) != 2 {
			return source.Result{}, catalog.ErrInvariant
		}
		index, err := strconv.Atoi(parts[1])
		if err != nil || strconv.Itoa(index) != parts[1] {
			return source.Result{}, catalog.ErrInvariant
		}
		directory, err := s.exportDirectory(parts[0])
		if err != nil {
			return source.Result{}, err
		}
		s.mu.Lock()
		run, err := loadRun(directory)
		s.mu.Unlock()
		if err != nil {
			return source.Result{}, err
		}
		job, err := s.Store.Job(ctx, item.JobID)
		if err != nil {
			return source.Result{}, err
		}
		if index < 0 || index >= len(run.Sources) {
			return source.Result{}, catalog.ErrInvariant
		}
		input := run.Sources[index]
		if input.Root.ID != job.RootID || input.Root.Revision != job.RootRevision || root.Identity != input.Root.Source.Identity || !source.Matches(item.Signature, input.Signature) {
			return source.Result{}, catalog.ErrConflict
		}
		grant, err := s.Store.AuthorizedRoot(ctx, job.RootID)
		if err != nil {
			return source.Result{}, err
		}
		if !grant.Active || grant.Revision != job.RootRevision {
			return source.Result{}, catalog.ErrConflict
		}
		if err := copyExportSource(ctx, directory, input, progress); err != nil {
			return source.Result{}, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, candidate := range run.Sources {
			if _, err := os.Lstat(filepath.Join(directory, filepath.FromSlash(candidate.Member.Name))); errors.Is(err, os.ErrNotExist) {
				return source.Result{SHA256: input.Member.SHA256, Bytes: input.Member.Bytes}, nil
			} else if err != nil {
				return source.Result{}, err
			}
		}
		if err := s.finalizeExport(ctx, directory, run); err != nil {
			return source.Result{}, err
		}
		return source.Result{SHA256: input.Member.SHA256, Bytes: input.Member.Bytes}, nil
	}}
}
func copyExportSource(ctx context.Context, directory string, input exportSource, progress func(int64) error) (result error) {
	if err := memberName(input.Member.Name); err != nil {
		return err
	}
	target := filepath.Join(directory, filepath.FromSlash(input.Member.Name))
	if _, err := os.Lstat(target); err == nil {
		actual, err := hashMember(ctx, directory, input.Member.Name)
		if err != nil {
			return err
		}
		if actual != input.Member {
			return fmt.Errorf("%w: staged export component differs from its manifest", catalog.ErrConflict)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := privateDirectory(filepath.Dir(target)); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".copy-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.Remove(file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	hash := sha256.New()
	err = (&source.Verifier{}).WithFile(ctx, input.Root.Source, input.Path, input.Signature, func(reader *os.File) error {
		writer := &exportProgress{writer: io.MultiWriter(file, hash), progress: progress}
		_, err := copyContext(ctx, writer, reader, input.Member.Bytes)
		return err
	})
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != input.Member.SHA256 {
		return fmt.Errorf("%w: original bytes changed since export snapshot", catalog.ErrConflict)
	}
	return publishPath(file.Name(), target)
}

type exportProgress struct {
	writer   io.Writer
	progress func(int64) error
	bytes    int64
}

func (w *exportProgress) Write(data []byte) (int, error) {
	n, err := w.writer.Write(data)
	w.bytes += int64(n)
	if err != nil {
		return n, err
	}
	if w.progress != nil {
		err = w.progress(w.bytes)
	}
	return n, err
}
func (s *Service) finalizeExport(ctx context.Context, directory string, run exportRun) error {
	target := filepath.Join(directory, "portable.tar.gz")
	if _, err := os.Lstat(target); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	graph, err := json.Marshal(run.Graph)
	if err != nil {
		return err
	}
	manifest := Manifest{Format: "piclib-portable-v1", Library: run.Graph.LibraryUUID, Schema: run.Graph.SchemaVersion, Portable: graph, Members: []Member{}, Sidecars: run.Sidecars, Warnings: run.Graph.Omissions,
		HighWater: catalog.HighWater{Photos: run.Graph.Counters.Photos, Versions: run.Graph.Counters.Versions, Representations: run.Graph.Counters.Representations, FileInstances: run.Graph.Counters.Files}}
	for _, input := range run.Sources {
		manifest.Members = append(manifest.Members, input.Member)
	}
	return writeArchive(ctx, directory, target, manifest)
}
func (s *Service) ExportStatus(ctx context.Context, id string) (ExportStatus, error) {
	directory, err := s.exportDirectory(id)
	if err != nil {
		return ExportStatus{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := loadRun(directory)
	if err != nil {
		return ExportStatus{}, err
	}
	return s.exportStatus(ctx, directory, run)
}
func (s *Service) exportStatus(ctx context.Context, directory string, run exportRun) (out ExportStatus, err error) {
	out = ExportStatus{ID: run.ID, State: "queued", Jobs: []catalog.Job{}, Warnings: run.Graph.Omissions}
	for _, id := range run.Jobs {
		job, err := s.Store.Job(ctx, id)
		if err != nil {
			return out, err
		}
		out.Jobs = append(out.Jobs, job)
		if job.State == "failed" || job.State == "cancelled" || job.State == "completed_with_errors" {
			out.State = "needs_review"
		} else if job.State == "running" && out.State != "needs_review" {
			out.State = "running"
		}
	}
	if _, err := os.Lstat(filepath.Join(directory, "portable.tar.gz")); err == nil {
		out.State = "completed"
	} else if !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	return out, nil
}
func (s *Service) OpenExport(ctx context.Context, id string) (*os.File, error) {
	directory, err := s.exportDirectory(id)
	if err != nil {
		return nil, err
	}
	status, err := s.ExportStatus(ctx, id)
	if err != nil {
		return nil, err
	}
	if status.State != "completed" {
		return nil, catalog.ErrConflict
	}
	target := filepath.Join(directory, "portable.tar.gz")
	info, err := os.Lstat(target)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, catalog.ErrInvariant
	}
	return os.Open(target)
}
