package statistics

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path"
	"strings"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

// LibraryAuxiliary observes app-owned cache/staging/preservation storage and,
// when a Store is supplied, catalog-derived artifact paths on current managed
// read grants. Construction performs no I/O. No originals are read or hashed.
func LibraryAuxiliary(library string, stores ...*catalog.Store) func(context.Context) ([]catalog.StatisticsAuxiliary, error) {
	return func(ctx context.Context) ([]catalog.StatisticsAuxiliary, error) {
		if a, ok := catalog.ContextAuthority(ctx); ok && (a.Capability != catalog.AdminLibrary || !a.Principal.Allows(catalog.AdminLibrary)) {
			return nil, catalog.ErrForbidden
		}
		var before catalog.StatisticsSnapshot
		if len(stores) > 0 && stores[0] != nil {
			var err error
			before, err = stores[0].Statistics(ctx)
			if err != nil {
				return nil, err
			}
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		out := []catalog.StatisticsAuxiliary{
			{ID: "sidecars", Label: "Known sidecars", State: "observed", UpdatedAt: now, Note: "Export sidecars and bounded known sidecar paths on current managed grants. Other source artifacts are not inventoried."},
			{ID: "manifests", Label: "Local metadata manifests", State: "observed", UpdatedAt: now, Note: "Standalone JSON metadata in application-owned preservation storage; remote manifests and archive internals are not included."},
			{ID: "recovery", Label: "Known recovery storage", State: "observed", UpdatedAt: now, Note: "Application-owned recovery and recorded recovery paths on current managed grants; not a scan of external or unjournaled recovery."},
			{ID: "backups", Label: "Retained private backups", State: "observed", UpdatedAt: now, Note: "Complete compressed backup artifacts retained in library/preservation. External downloaded copies are not inventoried."},
			{ID: "exports", Label: "Retained portable archives", State: "observed", UpdatedAt: now, Note: "Complete compressed portable archives, containing both metadata and payload; their internals are not attributed to photo or manifest bytes."},
			{ID: "cache", Label: "Other application cache", State: "observed", UpdatedAt: now, Note: "Application-owned filesystem cache excluding thumbnails/previews, which are counted separately from their catalog index."},
			{ID: "staging", Label: "Application staging", State: "observed", UpdatedAt: now, Note: "Pending uploads, archive expansion, export copies and snapshot staging; separate from tracked photo bytes."},
			{ID: "external", Label: "External auxiliary copies", State: "not_observed", Note: "Unbound backup/export copies, unmanaged sidecars, remote revision storage and disconnected sources are not traversed or assumed empty."},
		}
		metrics := map[string]*catalog.StatisticsAuxiliary{}
		for i := range out {
			metrics[out[i].ID] = &out[i]
		}
		remaining := 10000
		add := func(category string, size int64) {
			a := metrics[category]
			if size < 0 || size > math.MaxInt64-a.Bytes {
				a.State = "incomplete"
				return
			}
			a.Files++
			a.Bytes += size
		}
		classify := func(name string) string {
			switch {
			case strings.HasPrefix(name, "cache/"):
				return "cache"
			case strings.HasPrefix(name, "recovery/"):
				return "recovery"
			case strings.HasPrefix(name, "preservation/"):
				parts := strings.Split(name, "/")
				if len(parts) == 2 && strings.HasSuffix(name, ".tar.gz") {
					return "backups"
				}
				if strings.HasSuffix(name, "/portable.tar.gz") {
					return "exports"
				}
				if strings.HasSuffix(strings.ToLower(name), ".xmp") {
					return "sidecars"
				}
				if strings.HasSuffix(strings.ToLower(name), ".json") || strings.HasPrefix(path.Base(name), ".run-") {
					return "manifests"
				}
			}
			return "staging"
		}
		incomplete := func(name string) {
			category := classify(name)
			metrics[category].State = "incomplete"
			if name == "preservation" {
				for _, id := range []string{"sidecars", "manifests", "backups", "exports", "staging"} {
					metrics[id].State = "incomplete"
				}
			}
		}
		root, err := os.OpenRoot(library)
		if err != nil {
			for _, a := range metrics {
				if a.ID != "external" {
					a.State = "unavailable"
					a.UpdatedAt = ""
				}
			}
		} else {
			defer root.Close()
			var visit func(string, int) error
			visit = func(name string, depth int) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				if name == "cache/thumbnails" || name == "cache/previews" {
					return nil
				}
				if remaining <= 0 || depth > 32 {
					incomplete(name)
					return nil
				}
				remaining--
				info, err := root.Lstat(name)
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				if err != nil {
					incomplete(name)
					return nil
				}
				if info.Mode()&os.ModeSymlink != 0 {
					incomplete(name)
					return nil
				}
				if info.Mode().IsRegular() {
					add(classify(name), info.Size())
					return nil
				}
				if !info.IsDir() {
					incomplete(name)
					return nil
				}
				dir, err := root.Open(name)
				if err != nil {
					incomplete(name)
					return nil
				}
				defer dir.Close()
				for {
					entries, err := dir.ReadDir(128)
					for _, entry := range entries {
						if remaining <= 0 {
							incomplete(name)
							return nil
						}
						if err := visit(path.Join(name, entry.Name()), depth+1); err != nil {
							return err
						}
					}
					if errors.Is(err, io.EOF) {
						return nil
					}
					if err != nil {
						incomplete(name)
						return nil
					}
				}
			}
			for _, name := range []string{"cache", "staging", "preservation", "recovery"} {
				if err := visit(name, 0); err != nil {
					return nil, err
				}
			}
		}
		if len(stores) > 0 && stores[0] != nil {
			inventory, err := stores[0].StatisticsAuxiliaryInventory(ctx)
			if err != nil {
				return nil, err
			}
			seen := map[source.Identity]bool{}
			for _, r := range inventory {
				if r.Offline {
					metrics["sidecars"].State = "incomplete"
					metrics["recovery"].State = "incomplete"
					continue
				}
				if r.Incomplete {
					metrics["sidecars"].State = "incomplete"
					metrics["recovery"].State = "incomplete"
					metrics["staging"].State = "incomplete"
				}
				// Availability revalidates the granted directory identity without
				// listing it. Offline/dataless roots never get artifact traversal.
				if err := r.Root.Source.Available(); err != nil {
					metrics["sidecars"].State = "incomplete"
					metrics["recovery"].State = "incomplete"
					continue
				}
				for _, artifact := range r.Paths {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					if remaining <= 0 {
						metrics[artifact.Category].State = "incomplete"
						continue
					}
					remaining--
					if err := source.Relative(artifact.Path); err != nil {
						metrics[artifact.Category].State = "incomplete"
						continue
					}
					sig, err := r.Root.Source.Inspect(artifact.Path)
					if errors.Is(err, os.ErrNotExist) {
						continue
					}
					if err != nil {
						metrics[artifact.Category].State = "incomplete"
						continue
					}
					if seen[sig.Identity] {
						continue
					}
					seen[sig.Identity] = true
					add(artifact.Category, sig.Size)
				}
			}
		} else {
			metrics["sidecars"].Note += " Managed-root inventory was not configured."
			metrics["recovery"].Note += " Managed-root inventory was not configured."
		}
		if len(stores) > 0 && stores[0] != nil {
			after, err := stores[0].Statistics(ctx)
			if err != nil {
				return nil, err
			}
			if before.CurrentRevision != after.CurrentRevision || before.CurrentSyncRevision != after.CurrentSyncRevision {
				return nil, catalog.ErrConflict
			}
			for i := range out {
				out[i].CatalogRevision = before.CurrentRevision
				out[i].EvidenceRevision = before.CurrentSyncRevision
			}
		}
		return out, nil
	}
}
