package runtimehost

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func (l *listener) rotationProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, catalog.ErrInvalidMetadata) {
		problemCode(w, 409, "rotation_metadata_unavailable", err.Error())
		return
	}
	l.organizationProblem(w, err)
}

type RotationCommand struct {
	ExpectedRevision string `json:"expectedRevision"`
	SourceRevision   string `json:"sourceRevision"`
	Clockwise        bool   `json:"clockwise"`
}

type RotationDTO struct {
	FileID         string `json:"fileId"`
	PhotoRevision  string `json:"photoRevision"`
	FileRevision   string `json:"fileRevision"`
	SourceRevision string `json:"sourceRevision"`
	Orientation    int64  `json:"orientation"`
	CanCommit      bool   `json:"canCommit"`
	CommitReason   string `json:"commitReason"`
}

func (l *listener) rotationRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/library/files/"), "/")
	if len(parts) != 2 || parts[1] != "rotation" || r.URL.RawQuery != "" {
		problem(w, 404, "Rotation route not found")
		return
	}
	id, err := catalog.ParseID(parts[0])
	if err != nil {
		problem(w, 400, "Invalid rotation file ID")
		return
	}
	file, err := l.host.store.ObservedFile(r.Context(), id)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	grant, err := l.host.store.AuthorizedRoot(r.Context(), file.RootID)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	photo, err := l.host.store.Photo(r.Context(), file.PhotoID)
	if err != nil {
		l.organizationProblem(w, err)
		return
	}
	if !grant.Active || photo.Deleted || file.Status == "retired" {
		problem(w, 409, "Photo or source is no longer available")
		return
	}
	if r.Method == http.MethodPost {
		var input RotationCommand
		if !decode(w, r, &input) {
			return
		}
		expected, err := jobRevision(input.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Invalid photo revision")
			return
		}
		if err := l.host.store.RotateFile(r.Context(), id, expected, input.SourceRevision, input.Clockwise); err != nil {
			l.organizationProblem(w, err)
			return
		}
		file, err = l.host.store.ObservedFile(r.Context(), id)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		photo, err = l.host.store.Photo(r.Context(), file.PhotoID)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
	}
	value, err := file.EffectiveOrientation()
	if err != nil {
		l.rotationProblem(w, err)
		return
	}
	result := RotationDTO{FileID: string(id), PhotoRevision: strconv.FormatInt(photo.Revision, 10), FileRevision: strconv.FormatInt(file.Revision, 10), SourceRevision: catalog.ThumbnailSourceRevision(file), Orientation: int64(value)}
	original := file
	original.Orientation = 0
	sourceOrientation, err := original.EffectiveOrientation()
	if err != nil {
		l.rotationProblem(w, err)
		return
	}
	switch {
	case file.Status != "present":
		result.CommitReason = "File commits require the source to be online and present."
	case file.Orientation == 0 || sourceOrientation == value:
		result.CommitReason = "Rotation is already stored in the file; catalog rotation never writes originals."
	case file.Extraction.Format != "jpeg" && file.Extraction.Format != "jpg" && file.Extraction.Format != "orf":
		result.CommitReason = "File orientation commits support JPEG and ORF. This format keeps catalog-only rotation."
	default:
		result.CanCommit, err = l.host.store.WriteApproved(r.Context(), grant)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		if !result.CanCommit {
			result.CommitReason = "File commits require a managed source with separate write approval in file recovery. Reference sources remain read-only."
		}
	}
	reply(w, 200, result)
}
