package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/otuschhoff/piclib/internal/importers/migration"
)

func TestTagsBulkHistoryIsAffectedEdgeScopedAndGlobalManagementIsNotTruncated(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	tag, err := s.CreateTag(ctx, "widely assigned")
	if err != nil {
		t.Fatal(err)
	}
	target, err := s.CreateTag(ctx, "merge target")
	if err != nil {
		t.Fatal(err)
	}
	photos := []ID{}
	for batch := 0; batch < 3; batch++ {
		input := []TagPhotoInput{}
		for i := 0; i < 100; i++ {
			p, err := s.CreatePhoto(ctx, fmt.Sprintf("photo %d", batch*100+i))
			if err != nil {
				t.Fatal(err)
			}
			photos = append(photos, p.ID)
			input = append(input, TagPhotoInput{Photo: p.ID, ExpectedRevision: p.Revision})
		}
		m, err := s.MutateTags(ctx, tag.ID, tag.Revision, "add", input)
		if err != nil || m.Completed != 100 {
			t.Fatal(m, err)
		}
		tag = m.Tag
	}
	p, err := s.Photo(ctx, photos[0])
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.MutateTags(ctx, tag.ID, tag.Revision, "remove", []TagPhotoInput{{Photo: p.ID, ExpectedRevision: p.Revision}})
	if err != nil {
		t.Fatal(err)
	}
	var before, after string
	if err := s.db.QueryRow("SELECT before_json,after_json FROM tag_history WHERE id=?", m.HistoryID).Scan(&before, &after); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{before, after} {
		var snapshot tagSnapshot
		if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Photos) != 1 || snapshot.Photos[0].Photo != p.ID {
			t.Fatal("bounded mutation materialized other library assignments", len(snapshot.Photos))
		}
	}
	if m.Tag.Assigned != 299 {
		t.Fatal(m.Tag)
	}
	merge, err := s.ManageTag(ctx, tag.ID, m.Tag.Revision, "merge", "", target.ID, target.Revision)
	if err != nil || merge.Total != 299 {
		t.Fatal("global merge truncated memberships", merge, err)
	}
	target, err = s.Tag(ctx, target.ID)
	if err != nil || target.Assigned != 299 {
		t.Fatal(target, err)
	}
	restore, err := s.RestoreTagHistory(ctx, tag.ID, merge.HistoryID, merge.Tag.Revision)
	if err != nil || restore.Tag.Assigned != 299 || len(restore.Outcomes) != 299 {
		t.Fatal("global recovery truncated memberships", restore, err)
	}
	deleted, err := s.ManageTag(ctx, tag.ID, restore.Tag.Revision, "delete", "", "", 0)
	if err != nil || deleted.Total != 299 {
		t.Fatal("global delete truncated memberships", deleted, err)
	}
	restore, err = s.RestoreTagHistory(ctx, tag.ID, deleted.HistoryID, deleted.Tag.Revision)
	if err != nil || restore.Tag.Assigned != 299 {
		t.Fatal("global deletion recovery truncated memberships", restore, err)
	}
}

func TestTagsPortableSubsetOmitsExternalEdgesAndExcludedPrivateValues(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _, _, _, _ := testGraph(t, s)
	b, err := s.CreatePhoto(ctx, "unselected private photo")
	if err != nil {
		t.Fatal(err)
	}
	editTagLabelsForTest(t, s, b.ID, []string{"unselected private tag"})
	editTagLabelsForTest(t, s, a.ID, []string{"selected tag"})
	p, err := s.Photo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateComment(ctx, p.ID, p.Revision, CommentInput{Source: "excluded private comment", Readable: "excluded private comment", Format: "plain", Author: "excluded private author"}); err != nil {
		t.Fatal(err)
	}
	createTestPerson(t, s, "excluded private person")
	putTestMetadata(t, s, Metadata{Subject: Subject{Photo: a.ID}, Field: "exif.PrivateCredential", Value: json.RawMessage(`"excluded private credential"`), SourceKind: "embedded", SourceRef: "private-secret-path", SourceRevision: "secret-provider-token", Accepted: true})
	shared, err := s.CreateTag(ctx, "shared")
	if err != nil {
		t.Fatal(err)
	}
	input := []TagPhotoInput{}
	for _, id := range []ID{a.ID, b.ID} {
		p, err := s.Photo(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		input = append(input, TagPhotoInput{Photo: id, ExpectedRevision: p.Revision})
	}
	bulk, err := s.MutateTags(ctx, shared.ID, shared.Revision, "add", input)
	if err != nil {
		t.Fatal(err)
	}
	editTagLabelsForTest(t, s, a.ID, []string{"selected tag", "shared"})
	g, err := s.ExportPortable(ctx, PortableExportOptions{Photos: []ID{a.ID}, PayloadScope: PortableAllVersions, IncludeTags: true, IncludeHistory: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Photos) != 1 || g.Photos[0].ID != a.ID {
		t.Fatal("export leaked external photo", g.Photos)
	}
	for _, history := range g.TagHistory {
		if history.ID == bulk.HistoryID {
			t.Fatal("subset exported partial shared recovery event")
		}
		for _, snapshot := range []tagSnapshot{history.Before, history.After} {
			for _, tag := range snapshot.Tags {
				if tag.Assigned != 0 {
					t.Fatal("scoped history leaked global membership counts", tag)
				}
			}
			for _, photo := range snapshot.Photos {
				if photo.Photo != a.ID {
					t.Fatal("external history subject exported")
				}
			}
		}
	}
	if !slices.Contains(g.Omissions, "tag recovery events spanning unselected photos; no partial recovery journal exported") {
		t.Fatal("partial history omission not disclosed", g.Omissions)
	}
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"unselected private photo", "unselected private tag", "excluded private comment", "excluded private author", "excluded private person", "excluded private credential", "private-secret-path", "secret-provider-token"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("subset/consent leak", secret)
		}
	}
	target, _ := testStore(t)
	if err := target.ImportPortable(ctx, g, PortableImportOptions{MissingRootPath: filepath.Join(t.TempDir(), "missing")}); err != nil {
		t.Fatal(err)
	}
	if got := tagPhotoLabelsForTest(t, target, a.ID); !slices.Equal(got, []string{"selected tag", "shared"}) {
		t.Fatal("subset import lost approved assignments", got)
	}
}

func TestTagsPortableHistoryRejectsCrossPhotoAndNonTagMetadataAuthority(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _, _, _, _ := testGraph(t, s)
	b, err := s.CreatePhoto(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	editTagLabelsForTest(t, s, a.ID, []string{"a"})
	editTagLabelsForTest(t, s, b.ID, []string{"b"})
	putTestMetadata(t, s, Metadata{Subject: Subject{Photo: a.ID}, Field: "rating", Value: json.RawMessage(`5`), SourceKind: "user", SourceRef: overrideRef, SourceRevision: "1", Accepted: true})
	g, err := s.ExportPortable(ctx, PortableExportOptions{Photos: []ID{a.ID, b.ID}, PayloadScope: PortableAllVersions, IncludeTags: true, IncludeHistory: true})
	if err != nil {
		t.Fatal(err)
	}
	var foreign, nonTag int64
	for _, value := range g.Metadata {
		if value.Subject.Photo == b.ID && value.Field == "tags" {
			foreign = value.ID
		}
		if value.Subject.Photo == a.ID && value.Field == "rating" {
			nonTag = value.ID
		}
	}
	if foreign == 0 || nonTag == 0 {
		t.Fatal("fixture has no external metadata")
	}
	for i := range g.TagHistory {
		for j := range g.TagHistory[i].After.Photos {
			p := &g.TagHistory[i].After.Photos[j]
			if p.Photo == a.ID {
				for _, scenario := range []struct {
					name string
					id   int64
				}{{"cross_photo", foreign}, {"non_tag", nonTag}} {
					t.Run(scenario.name, func(t *testing.T) {
						p.Accepted = []int64{scenario.id}
						if err := g.Validate(); !errors.Is(err, ErrInvariant) {
							t.Fatal("invalid override authority accepted", err)
						}
					})
				}
				return
			}
		}
	}
	t.Fatal("fixture has no recovery subject")
}

func TestTagsDirectGroupingUndoRestoresExactIndependentAssignments(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, av, _, _, _ := testGraph(t, s)
	b, err := s.CreatePhoto(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	bv, err := s.AddVersion(ctx, b.ID, b.Revision, 1, "B")
	if err != nil {
		t.Fatal(err)
	}
	editTagLabelsForTest(t, s, a.ID, []string{"a", "shared"})
	editTagLabelsForTest(t, s, b.ID, []string{"b", "shared"})
	group, err := s.GroupPhotos(ctx, GroupInput{Photos: []ID{a.ID, b.ID}, Retained: a.ID, Preferred: av.ID, MetadataPhoto: a.ID, Order: []ID{av.ID, bv.ID}, ExpectedCatalogRevision: currentClock(t, s), Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UndoGroup(ctx, group.ID); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		id     ID
		labels []string
	}{{a.ID, []string{"a", "shared"}}, {b.ID, []string{"b", "shared"}}} {
		if got := tagPhotoLabelsForTest(t, s, want.id); !slices.Equal(got, want.labels) {
			t.Fatal("direct group undo changed assignments", got, want)
		}
	}
}

func TestTagsMigrationSourceFieldNormalizesWithoutMutatingImportedInput(t *testing.T) {
	raw := json.RawMessage(`["Café","Café","STRASSE","Straße"]`)
	field := migration.Field{Name: "tags", Value: raw}
	value, mapped, err := sourceFieldValue(field, "")
	if err != nil || !mapped || value != `["Café","STRASSE"]` {
		t.Fatal(value, mapped, err)
	}
	if string(field.Value) != string(raw) {
		t.Fatal("import normalization changed raw provenance")
	}
}
