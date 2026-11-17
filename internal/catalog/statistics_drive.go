package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"strings"
)

// These wire structs mirror the durable Phase22 metadata baseline, not its
// private account/folder identifiers. Keep field order/tags identical to the
// manifest's canonical JSON hashing contract.
type statisticsSyncMetadata struct {
	Comments []statisticsSyncComment `json:"comments,omitempty"`
	Albums   []statisticsSyncAlbum   `json:"albums,omitempty"`
	Version  *statisticsSyncVersion  `json:"version,omitempty"`
	People   []statisticsSyncFace    `json:"people,omitempty"`
}
type statisticsSyncComment struct {
	ID, Source, Format, Author string
	Deleted, VersionScoped     bool
}
type statisticsSyncAlbum struct{ ID, Name, Description string }
type statisticsSyncVersion struct {
	Photo, Version, Title   string
	Preferred               bool
	Representation, Role    string
	Position                int
	PreferredRepresentation bool
}
type statisticsSyncFace struct {
	ID, Person, Name, State string
	Region                  json.RawMessage
}
type statisticsSyncBaseline struct {
	Path, Hash, MetadataHash string
	File                     ID
	Tombstone                bool
	Metadata                 *statisticsSyncMetadata
}
type statisticsSelection struct {
	ID                      string                            `json:"id"`
	RootID                  ID                                `json:"rootId"`
	Subpath                 string                            `json:"subpath"`
	Enabled                 bool                              `json:"enabled"`
	State                   string                            `json:"state"`
	OriginalMetadataConsent bool                              `json:"originalMetadataConsent"`
	Comments                bool                              `json:"comments"`
	Albums                  bool                              `json:"albums"`
	Relationships           bool                              `json:"relationships"`
	People                  bool                              `json:"people"`
	RootRevision            int64                             `json:"rootRevision"`
	VerifiedAt              string                            `json:"verifiedAt"`
	Baselines               map[string]statisticsSyncBaseline `json:"baselines"`
}
type statisticsPlan struct {
	SelectionID string `json:"selectionId"`
	State       string `json:"state"`
	Error       string `json:"error"`
	Entries     []struct {
		Key            string           `json:"key"`
		Path           string           `json:"path"`
		Classification string           `json:"classification"`
		LocalFile      *struct{ ID ID } `json:"localFile"`
	}
}

func statisticsDrive(ctx context.Context, tx *sql.Tx, files []statisticsFile, configured bool) (out StatisticsDrive, err error) {
	out.Configured = configured
	var connected bool
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(json_extract(data,'$.connected')),0) FROM drive_records WHERE kind='account'").Scan(&connected); err != nil {
		return
	}
	out.Connected = configured && connected
	rows, e := tx.QueryContext(ctx, "SELECT data FROM drive_records WHERE kind='selection' ORDER BY id")
	if e != nil {
		err = e
		return
	}
	var selections []statisticsSelection
	for rows.Next() {
		var data string
		var sel statisticsSelection
		if e = rows.Scan(&data); e != nil {
			break
		}
		if e = json.Unmarshal([]byte(data), &sel); e != nil {
			break
		}
		visible := privateAccess(ctx)
		if !visible {
			for _, file := range files {
				if file.root == sel.RootID && (sel.Subpath == "" || file.path == sel.Subpath || strings.HasPrefix(file.path, sel.Subpath+"/")) {
					visible = true
					break
				}
			}
		}
		if visible {
			if sel.Enabled {
				out.EnabledSelections++
			} else {
				out.DisabledSelections++
			}
			if sel.VerifiedAt > out.LastVerifiedAt {
				out.LastVerifiedAt = sel.VerifiedAt
			}
		}
		selections = append(selections, sel)
	}
	if err = errors.Join(e, rows.Err(), rows.Close()); err != nil {
		return
	}
	rows, e = tx.QueryContext(ctx, "SELECT data FROM drive_records WHERE kind='plan' ORDER BY updated_ns DESC,id DESC")
	if e != nil {
		err = e
		return
	}
	plans := map[string]statisticsPlan{}
	for rows.Next() {
		var data string
		var plan statisticsPlan
		if e = rows.Scan(&data); e != nil {
			break
		}
		if e = json.Unmarshal([]byte(data), &plan); e != nil {
			break
		}
		if _, ok := plans[plan.SelectionID]; !ok && plan.State != "superseded" {
			plans[plan.SelectionID] = plan
		}
	}
	if err = errors.Join(e, rows.Err(), rows.Close()); err != nil {
		return
	}
	for i := range files {
		f := &files[i]
		if f.Kind != "managed" || f.Bytes > 128<<20 {
			continue
		}
		switch strings.ToLower(path.Ext(f.path)) {
		case ".jpg", ".jpeg", ".orf", ".png", ".tif", ".tiff":
		default:
			continue
		}
		worst := 0
		for _, sel := range selections {
			if !sel.Enabled || !sel.OriginalMetadataConsent || sel.RootID != f.root || sel.Subpath != "" && f.path != sel.Subpath && !strings.HasPrefix(f.path, sel.Subpath+"/") {
				continue
			}
			state, reason := 1, "Payload or approved metadata lacks a matching successful baseline"
			var baseline *statisticsSyncBaseline
			for _, b := range sel.Baselines {
				if b.File == f.FileID && !b.Tombstone {
					copy := b
					baseline = &copy
					break
				}
			}
			if baseline != nil && baseline.Hash != "" && baseline.Hash == f.Hash && baseline.Path == f.path && baseline.MetadataHash != "" && sel.VerifiedAt != "" && f.Status == "present" && out.Connected {
				var metadata statisticsSyncMetadata
				metadata, e = statisticsCurrentMetadata(ctx, tx, sel, *f)
				if e != nil {
					err = e
					return
				}
				data, e := json.Marshal(metadata)
				if e != nil {
					err = e
					return
				}
				sum := sha256.Sum256(data)
				if hex.EncodeToString(sum[:]) == baseline.MetadataHash {
					state, reason = 0, "Payload and required approved metadata match the last successful reconciliation"
				}
			}
			if !out.Connected {
				state, reason = 1, "Drive is unconfigured or disconnected; verification is historical"
			}
			if f.Status != "present" {
				state, reason = 1, "Source is missing or offline; bytes and hash are last observed"
			}
			var active bool
			var revision int64
			e = tx.QueryRowContext(ctx, "SELECT active,revision FROM authorized_roots WHERE root_id=?", sel.RootID).Scan(&active, &revision)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				err = e
				return
			}
			if !active || revision != sel.RootRevision {
				state, reason = 1, "Selection source authorization changed"
			}
			if plan, ok := plans[sel.ID]; ok {
				for _, entry := range plan.Entries {
					if (entry.LocalFile == nil || entry.LocalFile.ID != f.FileID) && entry.Path != f.path {
						continue
					}
					switch {
					case plan.State == "failed" || plan.Error != "":
						state, reason = 3, "Last selected-file reconciliation failed"
					case plan.State == "conflicted" || strings.Contains(entry.Classification, "conflict") || entry.Classification == "both_changed" || entry.Classification == "delete_conflict":
						state, reason = 2, "Selected-file reconciliation requires conflict resolution"
					case plan.State != "verified" && entry.Classification != "in_sync":
						if state < 1 {
							state, reason = 1, "Selected-file reconciliation is pending"
						}
					}
					break
				}
			}
			if f.categories&statisticsCategoryBit("drive_selected") == 0 || state > worst {
				worst = state
				f.Reason = reason
			}
			f.categories |= statisticsCategoryBit("drive_selected")
		}
		if f.categories&statisticsCategoryBit("drive_selected") != 0 {
			category := []string{"drive_verified", "drive_pending", "drive_conflicted", "drive_failed"}[worst]
			f.categories |= statisticsCategoryBit(category)
		}
	}
	return
}

func statisticsCurrentMetadata(ctx context.Context, tx *sql.Tx, sel statisticsSelection, f statisticsFile) (out statisticsSyncMetadata, err error) {
	identity := func(kind, local string) (string, error) {
		if local == "" {
			return "", nil
		}
		remote := local
		err := tx.QueryRowContext(ctx, "SELECT remote_id FROM drive_metadata_entities WHERE namespace=? AND kind=? AND local_id=?", sel.ID, kind, local).Scan(&remote)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return remote, err
	}
	if sel.Comments {
		rows, e := tx.QueryContext(ctx, "SELECT id,source,format,author,deleted,version_id IS NOT NULL FROM comments WHERE photo_id=? AND (version_id IS NULL OR version_id=?) ORDER BY created_at,id", f.PhotoID, f.version)
		if e != nil {
			return out, e
		}
		for rows.Next() {
			var c statisticsSyncComment
			if e = rows.Scan(&c.ID, &c.Source, &c.Format, &c.Author, &c.Deleted, &c.VersionScoped); e != nil {
				break
			}
			out.Comments = append(out.Comments, c)
		}
		if e = errors.Join(e, rows.Err(), rows.Close()); e != nil {
			return out, e
		}
		for i := range out.Comments {
			out.Comments[i].ID, err = identity("comment", out.Comments[i].ID)
			if err != nil {
				return
			}
		}
	}
	if sel.Albums {
		rows, e := tx.QueryContext(ctx, `SELECT a.id,a.name,a.description FROM albums a JOIN album_photos ap ON ap.album_id=a.id WHERE ap.photo_id=? AND a.kind='manual' AND a.deleted=0 ORDER BY a.position,a.id`, f.PhotoID)
		if e != nil {
			return out, e
		}
		for rows.Next() {
			var a statisticsSyncAlbum
			if e = rows.Scan(&a.ID, &a.Name, &a.Description); e != nil {
				break
			}
			out.Albums = append(out.Albums, a)
		}
		if e = errors.Join(e, rows.Err(), rows.Close()); e != nil {
			return out, e
		}
		for i := range out.Albums {
			out.Albums[i].ID, err = identity("album", out.Albums[i].ID)
			if err != nil {
				return
			}
		}
	}
	if sel.Relationships {
		v := &statisticsSyncVersion{Photo: string(f.PhotoID), Version: string(f.version), Representation: string(f.representation)}
		if err = tx.QueryRowContext(ctx, `SELECT v.title,coalesce(p.preferred_version_id=v.id,0),r.role,v.position,coalesce(v.preferred_representation_id=r.id,0)
			FROM photo_versions v JOIN photos p ON p.id=v.photo_id JOIN representations r ON r.version_id=v.id WHERE v.id=? AND r.id=?`, f.version, f.representation).
			Scan(&v.Title, &v.Preferred, &v.Role, &v.Position, &v.PreferredRepresentation); err != nil {
			return
		}
		for _, entity := range []struct {
			kind string
			id   *string
		}{{"photo", &v.Photo}, {"version", &v.Version}, {"representation", &v.Representation}} {
			*entity.id, err = identity(entity.kind, *entity.id)
			if err != nil {
				return
			}
		}
		out.Version = v
	}
	if sel.People {
		faces, e := readFaces(ctx, tx, "WHERE f.representation_id=? AND f.deleted=0", f.representation)
		if e != nil {
			return out, e
		}
		for _, face := range faces {
			region, e := json.Marshal(face.Region)
			if e != nil {
				return out, e
			}
			v := statisticsSyncFace{ID: face.ID, Person: face.Person, State: face.State, Region: region}
			if face.Person != "" {
				if err = tx.QueryRowContext(ctx, "SELECT name FROM people WHERE id=? AND deleted=0", face.Person).Scan(&v.Name); err != nil {
					return
				}
			}
			v.ID, err = identity("face", v.ID)
			if err != nil {
				return
			}
			v.Person, err = identity("person", v.Person)
			if err != nil {
				return
			}
			out.People = append(out.People, v)
		}
	}
	return
}
