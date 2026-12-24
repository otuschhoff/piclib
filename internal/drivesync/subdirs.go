package drivesync

import (
	"context"
	"path"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

const (
	maxRemoteFolderDepth = 32
	walkTreeConcurrency  = 8
)

// remoteFolderTree tracks the mirrored subdirectory hierarchy under a Drive
// selection's root folder and serializes subfolder creation across parallel
// upload workers so duplicate folders are never created.
type remoteFolderTree struct {
	mu     sync.Mutex
	rootID string
	byPath map[string]string
	byID   map[string]string
}

func newRemoteFolderTree(rootID string) *remoteFolderTree {
	return &remoteFolderTree{
		rootID: rootID,
		byPath: map[string]string{"": rootID},
		byID:   map[string]string{rootID: ""},
	}
}

func (t *remoteFolderTree) hasID(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.byID[id]
	return ok
}

func (t *remoteFolderTree) pathFor(id string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.byID[id]
}

func (t *remoteFolderTree) idFor(relDir string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	id, ok := t.byPath[relDir]
	return id, ok
}

// relativeSubdir returns the directory path relative to sel.Subpath (e.g.
// "2024/2024-06" for "2024/2024-06/photo.jpg" when subpath == "", or "" for
// files directly inside sel.Subpath).
func relativeSubdir(subpath, fullPath string) string {
	rel := fullPath
	if subpath != "" {
		if strings.HasPrefix(fullPath, subpath+"/") {
			rel = strings.TrimPrefix(fullPath, subpath+"/")
		}
	}
	dir := path.Dir(rel)
	if dir == "." || dir == "/" {
		return ""
	}
	return dir
}

// walkRemoteTree recursively lists all files and owned subfolders under rootID
// using a bounded concurrent worker pool, returning non-folder files and the
// discovered folder tree.
func walkRemoteTree(ctx context.Context, p Provider, rootID string, cache map[string]driveprovider.File) ([]driveprovider.File, *remoteFolderTree, error) {
	tree := newRemoteFolderTree(rootID)
	type folderTask struct {
		id, relPath string
		depth       int
	}
	walkCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		mu       sync.Mutex
		files    []driveprovider.File
		visited  = map[string]bool{rootID: true}
		firstErr error
	)
	setErr := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
		mu.Unlock()
	}

	// Process level-by-level in parallel so all YYYY and YYYY/YYYY-MM folders
	// are listed concurrently without unbounded goroutines or map races.
	frontier := []folderTask{{id: rootID, relPath: "", depth: 0}}
	for len(frontier) > 0 {
		if walkCtx.Err() != nil {
			break
		}
		workers := min(walkTreeConcurrency, len(frontier))
		jobs := make(chan folderTask, len(frontier))
		for _, task := range frontier {
			jobs <- task
		}
		close(jobs)

		var nextFrontier []folderTask
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for task := range jobs {
					if walkCtx.Err() != nil {
						return
					}
					if task.depth > maxRemoteFolderDepth {
						setErr(ErrUnsupported)
						return
					}
					// Use a per-folder cache snapshot so remoteInventory never
					// races on the caller's shared cache map.
					var localCache map[string]driveprovider.File
					if cache != nil {
						localCache = make(map[string]driveprovider.File)
					}
					entries, err := remoteInventory(walkCtx, p, task.id, localCache)
					if err != nil {
						setErr(err)
						return
					}
					mu.Lock()
					if firstErr != nil {
						mu.Unlock()
						return
					}
					if cache != nil {
						for k, v := range localCache {
							cache[k] = v
						}
					}
					for _, f := range entries {
						if f.MIMEType == driveprovider.FolderMIME {
							if f.Trashed || f.DriveID != "" || !f.OwnedByMe || !contains(f.Parents, task.id) {
								firstErr = ErrReview
								cancel()
								mu.Unlock()
								return
							}
							if path.Base(f.Name) != f.Name || sourcePath(f.Name) != nil {
								firstErr = ErrUnsupported
								cancel()
								mu.Unlock()
								return
							}
							if visited[f.ID] {
								firstErr = ErrReview
								cancel()
								mu.Unlock()
								return
							}
							visited[f.ID] = true
							childRel := f.Name
							if task.relPath != "" {
								childRel = task.relPath + "/" + f.Name
							}
							if existing, dup := tree.byPath[childRel]; dup && existing != f.ID {
								firstErr = ErrReview
								cancel()
								mu.Unlock()
								return
							}
							tree.byPath[childRel] = f.ID
							tree.byID[f.ID] = childRel
							nextFrontier = append(nextFrontier, folderTask{id: f.ID, relPath: childRel, depth: task.depth + 1})
							continue
						}
						files = append(files, f)
						if len(files) > MaxRemoteObjects {
							firstErr = ErrUnsupported
							cancel()
							mu.Unlock()
							return
						}
					}
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return nil, nil, firstErr
		}
		frontier = nextFrontier
	}
	if firstErr != nil {
		return nil, nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return files, tree, nil
}

// ensureDir creates any missing Drive subfolders along relDir (e.g. "2024/2024-06")
// and returns the leaf folder ID. Safe for concurrent calls from parallel workers.
func (t *remoteFolderTree) ensureDir(ctx context.Context, p Provider, relDir string) (string, error) {
	if relDir == "" || relDir == "." {
		return t.rootID, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if id, ok := t.byPath[relDir]; ok {
		return id, nil
	}
	parts := strings.Split(relDir, "/")
	if len(parts) > maxRemoteFolderDepth {
		return "", ErrUnsupported
	}
	parentID := t.rootID
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		if id, ok := t.byPath[cur]; ok {
			parentID = id
			continue
		}
		id, err := p.GenerateID(ctx)
		if err != nil {
			return "", err
		}
		created, err := p.CreateFolder(ctx, id, part, parentID, uuid.NewString())
		if err != nil {
			return "", err
		}
		t.byPath[cur] = created.ID
		t.byID[created.ID] = cur
		parentID = created.ID
	}
	return parentID, nil
}
