package catalog

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

func TestProductionBrowseQueriesPreserveFiltersAndSnapshot(t *testing.T) {
	store, _ := testStore(t)
	photo, _, representation, root, file := testGraph(t, store)
	ctx := context.Background()
	current, err := store.Photo(ctx, photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePhoto(ctx, photo.ID, current.Revision, "Summer 100%_ panorama"); err != nil {
		t.Fatal(err)
	}
	query := BrowseQuery{Search: "100%_", Sort: "name", Direction: "asc", Limit: 200}
	page, err := store.Browse(ctx, query)
	if err != nil || len(page.Items) != 1 || page.Items[0].Photo != photo.ID || page.Items[0].Format != representation.Format || page.Total != 1 {
		t.Fatalf("literal search/graph projection: %+v %v", page, err)
	}
	query.Search = string(photo.ID)
	query.Root = root.ID
	page, err = store.Browse(ctx, query)
	if err != nil || page.Total != 1 || page.Items[0].Path != file.RelativePath {
		t.Fatalf("ID/root lookup: %+v %v", page, err)
	}
	query.Status = "missing"
	page, err = store.Browse(ctx, query)
	if err != nil || page.Total != 0 {
		t.Fatalf("status filter: %+v %v", page, err)
	}
	query.Status = ""
	query.Search = ""
	query.Format = "orf"
	page, err = store.Browse(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	query.Format = ""
	query.Revision = page.Revision
	if _, err := store.CreatePhoto(ctx, "new record"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Browse(ctx, query); !errors.Is(err, ErrStaleCursor) {
		t.Fatalf("mixed revision page accepted: %v", err)
	}
	query.Revision = 0
	query.Root = ""
	query.Search = ""
	query.Sort = "date"
	query.Direction = "desc"
	query.Limit = 1
	page, err = store.Browse(ctx, query)
	if err != nil || page.Total != 2 || len(page.Items) != 1 {
		t.Fatalf("bounded descending page: %+v %v", page, err)
	}
	query.Offset = 1
	next, err := store.Browse(ctx, query)
	if err != nil || len(next.Items) != 1 || next.Items[0].Photo == page.Items[0].Photo {
		t.Fatalf("unstable tie-break ordering: %+v %v", next, err)
	}
	for _, bad := range []BrowseQuery{{Sort: "DROP TABLE", Direction: "asc", Limit: 200}, {Sort: "added", Direction: "desc", Limit: 201}, {Sort: "name", Direction: "asc", Limit: 1, Offset: 1_000_001}, {Sort: "added", Direction: "asc", Limit: 1, Search: string([]byte{0xff})}} {
		if _, err := store.Browse(ctx, bad); err == nil {
			t.Fatalf("invalid query accepted: %+v", bad)
		}
	}
}

func BenchmarkProductionBrowse100k(b *testing.B) {
	// This benchmark measures catalog windows, not source or GUI certification.
	store, err := Open(context.Background(), filepath.Join(b.TempDir(), "state"))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	if _, err := store.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000) INSERT INTO photos(description) SELECT printf('Synthetic %06d',i) FROM n`); err != nil {
		b.Fatal(err)
	}
	if _, err := store.db.Exec(`INSERT INTO roots(id,path,kind,case_sensitive,normalization) VALUES(1,'/synthetic-benchmark','reference',1,'NFC');
INSERT INTO authorized_roots(root_id,device,inode) VALUES(1,'1','1');
INSERT INTO photo_versions(id,photo_id,number,title) SELECT id,id,1,'Original' FROM photos;
INSERT INTO representations(id,version_id,role,format,width,height) SELECT id,id,'original','jpeg',40,30 FROM photos;
UPDATE photos SET preferred_version_id=id;
UPDATE photo_versions SET preferred_representation_id=id;
INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns) SELECT id,id,1,printf('photo-%06d.jpg',id),printf('photo-%06d.jpg',id),'present',100,1 FROM photos;
INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction)
SELECT id,'1',CAST(id AS TEXT),'1',json_object('Identity',json_object('Device',1,'Inode',id),'Birth',1,'Size',100),'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','synthetic', '{"format":"jpeg","width":40,"height":30,"metadata":{"tags":{"IFD0:Make":"synthetic","IFD0:Model":"camera"}}}' FROM photos;
INSERT INTO metadata_values(photo_id,version_id,representation_id,field,value_json,source_kind,source_ref,source_revision,accepted) SELECT id,id,id,'capture_date','{"original":"2020:01:02 03:04:05","local":"2020-01-02T03:04:05","precision":"second"}','embedded','synthetic','1',1 FROM photos;`); err != nil {
		b.Fatal(err)
	}
	for _, at := range []int{0, 50000, 99800} {
		b.Run(fmt.Sprint(at), func(b *testing.B) {
			for range b.N {
				page, err := store.Browse(context.Background(), BrowseQuery{Sort: "added", Direction: "asc", Limit: 200, Offset: at})
				if err != nil || len(page.Items) != 200 || page.Total != 100000 {
					b.Fatalf("window: %+v %v", page, err)
				}
			}
		})
	}
}
