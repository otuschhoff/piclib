package catalog

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/otuschhoff/piclib/internal/statistics/testfixture"
)

func TestBrowsePreferredFileMatchesExhaustiveRanking(t *testing.T) {
	store, _ := testStore(t)
	ctx := t.Context()
	if err := testfixture.Populate(ctx, store.db, 96); err != nil {
		t.Fatal(err)
	}
	_, err := store.db.ExecContext(ctx, `
INSERT INTO photo_versions(id,photo_id,number,title) SELECT 1000+id,id,2,'Alternate' FROM photos;
INSERT INTO representations(id,version_id,role,format,width,height) SELECT 1000+id,1000+id,'original','png',64,48 FROM photos;
UPDATE photo_versions SET preferred_representation_id=id WHERE id>1000;
INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns)
SELECT 1000+id,1000+id,2,printf('alternate-%d.png',id),printf('alternate-%d.png',id),'present',200,1 FROM photos;
INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction)
SELECT 1000+file_id,device,cast(1000+file_id AS TEXT),birth,signature,sha256,pipeline,extraction FROM file_observations WHERE file_id<=96;
INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns)
SELECT 2000+id,representation_id,3-root_id,'copy-'||relative_path,'copy-'||path_key,'present',size_bytes,modified_ns FROM file_instances WHERE id<=96;
INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction)
SELECT 2000+file_id,device,cast(2000+file_id AS TEXT),birth,signature,sha256,pipeline,extraction FROM file_observations WHERE file_id<=96;
UPDATE photos SET preferred_version_id=1000+id WHERE id%5=0;
UPDATE photo_versions SET preferred_representation_id=NULL WHERE photo_id%7=0;
UPDATE photos SET preferred_version_id=NULL WHERE id%11=0;
UPDATE file_instances SET status='retired' WHERE id%13=0;
DELETE FROM file_observations WHERE file_id%17=0;
UPDATE authorized_roots SET active=0 WHERE root_id=2;
UPDATE photos SET deleted=1 WHERE id%19=0;
`)
	if err != nil {
		t.Fatal(err)
	}
	type choice struct{ file, path, status, format string }
	for _, root := range []ID{"", "1", "2"} {
		t.Run("root="+string(root), func(t *testing.T) {
			// Keep the exhaustive pre-optimization ranking as an independent oracle.
			scope := ""
			args := []any{}
			if root != "" {
				scope = " AND fi.root_id=?"
				args = append(args, root)
			}
			query := `SELECT p.id,CASE WHEN o.file_id IS NOT NULL THEN f.id END,coalesce(f.relative_path,''),
CASE WHEN o.file_id IS NULL THEN 'unbacked' WHEN a.active=0 THEN 'revoked' ELSE f.status END,coalesce(r.format,'')
FROM photos p LEFT JOIN file_instances f ON f.id=(
SELECT fi.id FROM file_instances fi JOIN representations ri ON ri.id=fi.representation_id
JOIN photo_versions vi ON vi.id=ri.version_id LEFT JOIN authorized_roots ai ON ai.root_id=fi.root_id
WHERE vi.photo_id=p.id AND fi.status!='retired'` + scope + `
ORDER BY (vi.id=p.preferred_version_id) DESC,(ri.id=vi.preferred_representation_id) DESC,
(fi.status='present' AND coalesce(ai.active,0)=1) DESC,(fi.status='present') DESC,fi.id LIMIT 1)
LEFT JOIN representations r ON r.id=f.representation_id
LEFT JOIN file_observations o ON o.file_id=f.id
LEFT JOIN authorized_roots a ON a.root_id=f.root_id WHERE p.deleted=0`
			if root != "" {
				query += " AND f.root_id=?"
				args = append(args, root)
			}
			rows, err := store.db.QueryContext(ctx, query, args...)
			if err != nil {
				t.Fatal(err)
			}
			expected := map[ID]choice{}
			for rows.Next() {
				var id ID
				var file sql.NullInt64
				var item choice
				if err := rows.Scan(&id, &file, &item.path, &item.status, &item.format); err != nil {
					t.Fatal(err)
				}
				if file.Valid {
					id, err := EncodeID(file.Int64)
					if err != nil {
						t.Fatal(err)
					}
					item.file = string(id)
				}
				expected[id] = item
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				t.Fatal(err)
			}
			for _, sort := range []string{"added", "name", "date"} {
				page, err := store.Browse(ctx, BrowseQuery{Root: root, Sort: sort, Direction: "asc", Limit: 200})
				if err != nil || len(page.Items) != len(expected) || page.Total != len(expected) {
					t.Fatalf("%s window count differs: %d/%d expected %d: %v", sort, len(page.Items), page.Total, len(expected), err)
				}
				for _, item := range page.Items {
					got := choice{path: item.Path, status: item.Status, format: item.Format}
					if item.File != nil {
						got.file = string(*item.File)
					}
					if want, ok := expected[item.Photo]; !ok || got != want {
						t.Fatalf("%s photo %s selected %+v, exhaustive ranking selected %+v", sort, item.Photo, got, want)
					}
				}
			}
			page, err := store.Browse(ctx, BrowseQuery{Root: root, Sort: "added", Direction: "asc", Offset: 200, Limit: 200})
			if err != nil || len(page.Items) != 0 || page.Total != len(expected) {
				t.Fatalf("out-of-range page lost its exact total: %+v %v", page, err)
			}
		})
	}
}
