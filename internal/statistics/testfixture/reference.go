// Package testfixture builds deterministic SQL-only reference catalogs for
// statistics acceptance. It never reads or hashes source originals.
package testfixture

import (
	"context"
	"database/sql"
	"fmt"
)

func Populate(ctx context.Context, db *sql.DB, photos int) error {
	_, err := db.ExecContext(ctx, fmt.Sprintf(`
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<%[1]d)
INSERT INTO photos(id,description) SELECT i,printf('Reference photo %%06d',i) FROM n;
INSERT INTO roots(id,path,kind,case_sensitive,normalization) VALUES(1,'/reference-not-mounted/managed','managed',1,'NFC'),(2,'/reference-not-mounted/discovery','reference',1,'NFC');
INSERT INTO authorized_roots(root_id,device,inode) VALUES(1,'1','1'),(2,'1','2');
INSERT INTO photo_versions(id,photo_id,number,title) SELECT id,id,1,'Original' FROM photos;
INSERT INTO representations(id,version_id,role,format,width,height) SELECT id,id,'original','jpeg',4032,3024 FROM photos;
INSERT INTO representations(id,version_id,role,format,width,height) SELECT %[1]d+id,id,'raw','orf',5184,3888 FROM photos WHERE id%%2=0;
UPDATE photos SET preferred_version_id=id;
UPDATE photo_versions SET preferred_representation_id=id;
INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns)
SELECT id,id,CASE WHEN id%%3=0 THEN 2 ELSE 1 END,printf('photos/%%06d.jpg',id),printf('photos/%%06d.jpg',id),
CASE WHEN id%%101=0 THEN 'missing' WHEN id%%103=0 THEN 'offline' ELSE 'present' END,1048576+((id-1)/2)%%100*10,1 FROM photos;
INSERT INTO file_instances(id,representation_id,root_id,relative_path,path_key,status,size_bytes,modified_ns)
SELECT %[1]d+id,%[1]d+id,CASE WHEN id%%3=0 THEN 2 ELSE 1 END,printf('photos/%%06d.orf',id),printf('photos/%%06d.orf',id),'present',12582912+((id-1)/4)%%100*10,1 FROM photos WHERE id%%2=0;
INSERT INTO file_observations(file_id,device,inode,birth,signature,sha256,pipeline,extraction)
SELECT f.id,'1',cast(f.id AS TEXT),'1',json_object('Identity',json_object('Device',1,'Inode',f.id),'Birth',1,'Size',f.size_bytes,'Modified',f.modified_ns),
printf('%%064x',CASE WHEN r.format='jpeg' THEN (f.id-1)/2+1 ELSE (r.version_id-1)/4+%[1]d END),'reference-v1',
json_object('format',r.format,'width',r.width,'height',r.height,'metadata',json_object('tags',json_object('IFD0:Make','OLYMPUS','IFD0:Model','OM-D E-M1')))
FROM file_instances f JOIN representations r ON r.id=f.representation_id;
INSERT INTO metadata_values(photo_id,field,value_json,source_kind,source_ref,source_revision,accepted)
SELECT id,'capture_date',json_object('original',cast(2000+id%%20 AS TEXT),'local',cast(2000+id%%20 AS TEXT),'precision','year'),'embedded','reference-fixture','1',1 FROM photos WHERE id%%20!=0;
`, photos))
	return err
}
