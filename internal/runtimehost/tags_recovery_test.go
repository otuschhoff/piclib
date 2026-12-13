package runtimehost

import (
	"context"
	"strconv"
	"testing"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestTagAPIMergeLatestHistoryRecoveryWithSharedAndExclusiveMembership(t *testing.T) {
	_, store, client, _, _, observedFile := productionMediaHost(t)
	ctx := context.Background()
	observed, err := store.ObservedFile(ctx, catalog.ID(observedFile.ID))
	if err != nil {
		t.Fatal(err)
	}
	photos := []catalog.ID{observed.PhotoID}
	for _, name := range []string{"source only", "target only"} {
		p, err := store.CreatePhoto(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		photos = append(photos, p.ID)
	}
	source := decodeResponse[TagDTO](t, client.call("POST", "/api/v1/tags", jsonCommand(t, TagCreateCommand{Label: "Recovery source"}), 200))
	target := decodeResponse[TagDTO](t, client.call("POST", "/api/v1/tags", jsonCommand(t, TagCreateCommand{Label: "Recovery target"}), 200))
	for _, assignment := range []struct {
		tag    TagDTO
		photos []catalog.ID
	}{{source, photos[:2]}, {target, []catalog.ID{photos[0], photos[2]}}} {
		input := TagMutationCommand{TagID: assignment.tag.ID, ExpectedTagRevision: assignment.tag.Revision, Action: "add", Photos: []TagPhotoCommand{}}
		for _, id := range assignment.photos {
			p, err := store.Photo(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			input.Photos = append(input.Photos, TagPhotoCommand{PhotoID: string(id), ExpectedRevision: strconv.FormatInt(p.Revision, 10)})
		}
		decodeResponse[TagMutationDTO](t, client.call("POST", "/api/v1/tags/mutate", jsonCommand(t, input), 200))
	}
	source = decodeResponse[TagDTO](t, client.call("GET", "/api/v1/tags/"+source.ID, "", 200))
	target = decodeResponse[TagDTO](t, client.call("GET", "/api/v1/tags/"+target.ID, "", 200))
	mergeInput := TagMergeCommand{TargetID: target.ID, ExpectedRevision: source.Revision, ExpectedTargetRevision: target.Revision}
	preview := decodeResponse[TagMergeDTO](t, client.call("POST", "/api/v1/tags/"+source.ID+"/merge-preview", jsonCommand(t, mergeInput), 200))
	if preview.Photos != "3" || preview.Shared != "1" {
		t.Fatal(preview)
	}
	merge := decodeResponse[TagMutationDTO](t, client.call("POST", "/api/v1/tags/"+source.ID+"/merge", jsonCommand(t, mergeInput), 200))
	source = decodeResponse[TagDTO](t, client.call("GET", "/api/v1/tags/"+source.ID, "", 200))
	if source.Revision != merge.Tag.Revision {
		t.Fatal("returned source revision preceded final projection", source, merge)
	}
	history := decodeResponse[TagHistoryPage](t, client.call("GET", "/api/v1/tags/"+source.ID+"/history", "", 200))
	latest := history.History[len(history.History)-1]
	if latest.ID != merge.HistoryID || latest.Action != "merge" {
		t.Fatal("latest source history is not the committed merge", history, merge)
	}
	restore := decodeResponse[TagMutationDTO](t, client.call("POST", "/api/v1/tags/"+source.ID+"/restore", jsonCommand(t, TagRestoreCommand{HistoryID: latest.ID, ExpectedRevision: merge.Tag.Revision}), 200))
	if restore.Tag.Deleted || restore.Tag.Assigned != "2" {
		t.Fatal(restore)
	}
	target = decodeResponse[TagDTO](t, client.call("GET", "/api/v1/tags/"+target.ID, "", 200))
	if target.Assigned != "2" {
		t.Fatal("target membership not restored exactly", target)
	}
	client.call("POST", "/api/v1/tags/"+source.ID+"/restore", jsonCommand(t, TagRestoreCommand{HistoryID: latest.ID, ExpectedRevision: restore.Tag.Revision}), 409).Body.Close()
}
