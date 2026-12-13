package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/source"
)

func TestPortableOptionalRelationshipsCannotBypassValidation(t *testing.T) {
	f := newPortableFixture(t)
	ctx := context.Background()
	o := portableOptions(f.photo.ID)
	o.IncludeComments = true
	o.IncludeHistory = true
	o.IncludePeople = true
	o.IncludeLocation = true
	g, err := f.store.ExportPortable(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*PortableGraph){
		"history without consent": func(g *PortableGraph) { g.Options.IncludeHistory = false },
		"history revision":        func(g *PortableGraph) { g.CommentHistory[0].Revision = g.Comments[0].Revision + 1 },
		"foreign history photo":   func(g *PortableGraph) { g.CommentHistory[0].Photo = "zzz" },
		"foreign history version": func(g *PortableGraph) { id := ID("zzz"); g.CommentHistory[0].Version = &id },
		"current history mismatch": func(g *PortableGraph) {
			g.CommentHistory[len(g.CommentHistory)-1].Source = "Changed behind current record"
		},
		"missing current history": func(g *PortableGraph) { g.CommentHistory = g.CommentHistory[:len(g.CommentHistory)-1] },
		"foreign comment origin":  func(g *PortableGraph) { g.Comments[0].Origin = "zzz" },
		"people without consent":  func(g *PortableGraph) { g.Options.IncludePeople = false },
		"foreign face file":       func(g *PortableGraph) { g.Faces[0].File = "zzz" },
		"foreign person":          func(g *PortableGraph) { g.Faces[0].Person = uuid.NewString() },
		"oversized geometry":      func(g *PortableGraph) { g.Faces[0].Region.W = 2 },
		"accepted null":           func(g *PortableGraph) { g.Metadata[0].Value = json.RawMessage("null") },
		"payload bytes": func(g *PortableGraph) {
			var files []PortableFile
			for i := int64(1); i <= 5; i++ {
				file := g.Files[0]
				file.ID, _ = EncodeID(i)
				file.PayloadName = portablePayloadName(file.ID, "jpeg")
				file.SizeBytes = source.MaxBytes
				files = append(files, file)
			}
			g.Files = files
			g.Counters.Files = 5
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := clonePortable(t, g)
			mutate(bad)
			if bad.Validate() == nil {
				t.Fatal("accepted malformed optional data")
			}
		})
	}
}

func TestPortableRejectsPendingExternalStateAndWrongTargetSchema(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	p, v, _, _, _ := testGraph(t, s)
	g, err := s.ExportPortable(ctx, portableOptions(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	portableExec(t, s, `INSERT INTO migration_objects(library,kind,source_id,photo_id,version_id,state) VALUES('synthetic','version','pending',?,?,'reserved')`, p.ID, v.ID)
	if _, err := s.ExportPortable(ctx, portableOptions(p.ID)); !errors.Is(err, ErrInvariant) {
		t.Fatalf("exported pending external resource: %v", err)
	}
	dst, _ := testStore(t)
	before, _ := dst.Info(ctx)
	if _, err := dst.db.Exec(fmt.Sprintf("PRAGMA user_version=%d", len(migrationNames)-1)); err != nil {
		t.Fatal(err)
	}
	if err := dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}); !errors.Is(err, ErrInvariant) {
		t.Fatalf("target downgrade: %v", err)
	}
	after, _ := dst.Info(ctx)
	if after.UUID != before.UUID || portableCount(t, dst, "photos") != 0 {
		t.Fatal("wrong-schema target modified")
	}
	budget := portableExportBudget{used: PortableMaxBytes - 1}
	if err := budget.account(g); !errors.Is(err, ErrInvariant) {
		t.Fatalf("export byte budget not enforced: %v", err)
	}
}

func TestPortablePreservesExhaustedVersionNumbersAndDeletedAlbumTree(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	p, err := s.CreatePhoto(ctx, "Synthetic exhausted version namespace")
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.AddVersion(ctx, p.ID, p.Revision, math.MaxInt32, "Last numbered edition")
	if err != nil {
		t.Fatal(err)
	}
	folder, err := s.SaveAlbum(ctx, Album{Kind: "folder", Name: "Deleted parent"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.SaveAlbum(ctx, Album{Kind: "manual", Name: "Deleted child", Parent: &folder.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAlbum(ctx, child.ID, child.Revision); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAlbum(ctx, folder.ID, folder.Revision); err != nil {
		t.Fatal(err)
	}
	o := portableOptions(p.ID)
	o.IncludeAlbums = true
	g, err := s.ExportPortable(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Versions) != 1 || g.Versions[0].ID != v.ID || g.Versions[0].Position != math.MaxInt32 || g.Photos[0].NextVersionNumber != math.MaxInt32+1 {
		t.Fatalf("version namespace changed: %+v", g.Photos)
	}
	dst, _ := testStore(t)
	if err := dst.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}); err != nil {
		t.Fatal(err)
	}
	var next int64
	if err := dst.db.QueryRow("SELECT next_version_number FROM photos WHERE id=?", p.ID).Scan(&next); err != nil || next != math.MaxInt32+1 {
		t.Fatalf("version counter downgraded: %d %v", next, err)
	}
	if portableCount(t, dst, "albums") != 2 {
		t.Fatal("deleted album hierarchy not retained")
	}
}
