package synchronization

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/metadata"
	"github.com/otuschhoff/piclib/internal/metasync"
	"github.com/otuschhoff/piclib/internal/orientation"
	"github.com/otuschhoff/piclib/internal/source"
)

type Request struct {
	ID                                                    string
	File                                                  catalog.ID
	JPEG                                                  bool
	Description, Rating, Tags, Date, Location, Provenance bool
	NewFullFilename                                       bool
	Orientation                                           bool
}
type Preview struct {
	Prepared        catalog.ImportPreview
	Current         metasync.Metadata
	Proposed        metasync.Metadata
	Legacy          map[string]json.RawMessage
	ExternalChanged bool
	CatalogChanged  bool
	WriteApproved   bool
}

func PreviewSync(ctx context.Context, store *catalog.Store, request Request) (out Preview, err error) {
	parsed, err := uuid.Parse(request.ID)
	if err != nil || parsed.String() != request.ID {
		return out, catalog.ErrInvariant
	}
	if !request.Description && !request.Rating && !request.Tags && !request.Date && !request.Location && !request.Provenance && !request.Orientation {
		return out, fmt.Errorf("%w: choose at least one metadata field", catalog.ErrInvariant)
	}
	if request.Orientation && (request.JPEG || request.Description || request.Rating || request.Tags || request.Date || request.Location || request.Provenance || request.NewFullFilename) {
		return out, fmt.Errorf("%w: orientation commits cannot include other metadata changes", catalog.ErrInvariant)
	}
	file, err := store.ObservedFile(ctx, request.File)
	if err != nil {
		return out, err
	}
	if file.Status != "present" {
		return out, catalog.ErrConflict
	}
	grant, err := store.AuthorizedRoot(ctx, file.RootID)
	if err != nil {
		return out, err
	}
	if !grant.Active {
		return out, catalog.ErrConflict
	}
	view, err := store.FileMetadata(ctx, file.ID)
	if err != nil {
		return out, err
	}
	patch, warnings, err := catalogPatch(ctx, store, file, view, request)
	if err != nil {
		return out, err
	}
	if !request.Orientation && patch.Description == nil && patch.Rating == nil && patch.Tags == nil && patch.Date == nil && patch.Location == nil && patch.Provenance == nil {
		return out, fmt.Errorf("%w: none of the selected fields has a resolved catalog value; edit metadata or select a populated field before synchronization", catalog.ErrInvariant)
	}
	out.Prepared = catalog.ImportPreview{ID: request.ID, Revision: view.CatalogRevision, Expires: time.Now().Add(10 * time.Minute).Unix()}
	out.Prepared.Plan = catalog.OperationPlan{Destination: grant, CatalogRevision: view.CatalogRevision, Warnings: warnings}
	rootID, fileID := file.RootID, file.ID
	f := catalog.OperationFile{SourceRoot: &rootID, SourceRevision: grant.Revision, Source: file.RelativePath, Signature: file.Signature, SHA256: file.SHA256, SourceFile: &fileID, SourceFileRevision: file.Revision, Extraction: file.Extraction, Sidecar: !request.JPEG && !request.Orientation}
	g := &catalog.MetadataSyncGuard{Photo: file.PhotoID, PhotoRevision: view.Photo.Revision, JPEG: request.JPEG}
	fields, err := json.Marshal(patch)
	if err != nil {
		return out, err
	}
	g.Fields = fields
	if request.Orientation {
		if file.Orientation < 1 || file.Orientation > 8 {
			return out, fmt.Errorf("%w: save a catalog rotation before committing it to the file", catalog.ErrConflict)
		}
		g.Orientation = file.Orientation
		g.JPEG = strings.EqualFold(file.Extraction.Format, "jpeg") || strings.EqualFold(file.Extraction.Format, "jpg")
		if !g.JPEG && !strings.EqualFold(file.Extraction.Format, "orf") {
			return out, fmt.Errorf("%w: orientation file commits support JPEG and ORF only", metasync.ErrUnsupported)
		}
		f.Destination = file.RelativePath
		g.Existing, g.ExistingHash = &file.Signature, file.SHA256
		fields, err = json.Marshal(map[string]int{"orientation": g.Orientation})
		if err != nil {
			return out, err
		}
		g.Fields = fields
		err = (&source.Verifier{}).WithFile(ctx, grant.Source, file.RelativePath, file.Signature, func(input *os.File) error {
			report, err := orientation.Rewrite(ctx, input, file.Signature.Size, io.Discard, file.Extraction.Format, g.Orientation)
			if err != nil {
				return err
			}
			if report.InputHash != file.SHA256 {
				return catalog.ErrConflict
			}
			g.NewHash, g.NewBytes = report.OutputHash, report.OutputBytes
			out.Legacy = map[string]json.RawMessage{"orientation": json.RawMessage(strconv.Itoa(report.Before))}
			return nil
		})
		if err != nil {
			return out, err
		}
		out.Prepared.Plan.Warnings = append(out.Prepared.Plan.Warnings, "Only EXIF orientation is committed. Compressed image/sensor data and MakerNotes are preserved. The complete original is retained in private same-root recovery; undo is conditional on unchanged files and catalog state. Other physical copies are not rewritten.")
	} else if request.JPEG {
		if !strings.EqualFold(file.Extraction.Format, "jpeg") && !strings.EqualFold(file.Extraction.Format, "jpg") {
			return out, fmt.Errorf("%w: ORF and other containers are immutable; use an XMP sidecar", catalog.ErrInvariant)
		}
		f.Destination = file.RelativePath
		g.Existing = &file.Signature
		g.ExistingHash = file.SHA256
		g.Packet = string(fields)
		err = (&source.Verifier{}).WithFile(ctx, grant.Source, file.RelativePath, file.Signature, func(input *os.File) error {
			inspection, err := metasync.InspectJPEG(ctx, input)
			if err != nil {
				return err
			}
			if inspection.Hash != file.SHA256 {
				return catalog.ErrConflict
			}
			out.Current = inspection.Metadata
			if _, err := input.Seek(0, io.SeekStart); err != nil {
				return err
			}
			legacy, legacyErr := (metadata.Reader{}).ReadFile(ctx, input)
			out.Legacy = map[string]json.RawMessage{}
			if legacyErr != nil {
				out.Prepared.Plan.Warnings = append(out.Prepared.Plan.Warnings, "Legacy EXIF could not be interpreted: it remains byte-for-byte unchanged, and agreement with XMP is not claimed.")
			} else {
				for key, value := range legacy.Tags {
					lower := strings.ToLower(key)
					for _, known := range []string{"imagedescription", "datetimeoriginal", "datetime", "gpslatitude", "gpslongitude", "rating", "xpkeywords", "usercomment"} {
						if strings.Contains(lower, known) && len(value) <= 8192 {
							out.Legacy[key] = value
							break
						}
					}
				}
			}
			if _, err := input.Seek(0, io.SeekStart); err != nil {
				return err
			}
			report, err := metasync.RewriteJPEG(ctx, input, io.Discard, patch)
			if err != nil {
				return err
			}
			if !report.NonXMPUnchanged || report.InputHash != file.SHA256 {
				return errors.New("JPEG non-XMP preservation proof failed")
			}
			g.NewHash = report.OutputHash
			g.NewBytes = report.OutputBytes
			if report.LegacyEXIFMayDiffer {
				out.Prepared.Plan.Warnings = append(out.Prepared.Plan.Warnings, "JPEG user fields are written only to standard XMP. Legacy EXIF values shown below, MakerNotes, orientation, ICC profiles and compressed scans remain unchanged; competing EXIF/XMP values are not silently reconciled.")
			}
			return nil
		})
		if err != nil {
			return out, err
		}
		out.Prepared.Plan.Warnings = append(out.Prepared.Plan.Warnings, "JPEG replacement creates a new inode and retains the complete original in a private same-root recovery file. Explicit separate JPEG consent and current root write approval are required.")
		// The codec is deterministic; inspecting the merged packet avoids a
		// second temporary JPEG solely to display known proposed XMP values.
		out.Proposed = applyPatch(out.Current, patch)
	} else {
		sidecar, issues, err := grant.Source.PlanSidecars(ctx, file.RelativePath)
		if err != nil {
			return out, err
		}
		f.Destination = file.RelativePath + ".xmp"
		if sidecar != nil {
			f.Destination = sidecar.Path
		}
		if len(issues) > 0 && !request.NewFullFilename {
			return out, fmt.Errorf("%w: sidecar association needs explicit full-filename decision: %s", catalog.ErrConflict, strings.Join(issues, "; "))
		}
		out.Prepared.Plan.Warnings = append(out.Prepared.Plan.Warnings, issues...)
		var packet []byte
		if existing, err := grant.Source.Inspect(f.Destination); err == nil {
			if sidecar == nil {
				return out, fmt.Errorf("%w: ambiguous full-filename XMP association", catalog.ErrConflict)
			}
			if existing.Size > metasync.MaxXMPBytes {
				return out, metasync.ErrLimit
			}
			g.Existing = &existing
			checked, err := (&source.Verifier{}).Verify(ctx, grant.Source, f.Destination, existing, nil)
			if err != nil {
				return out, err
			}
			g.ExistingHash = checked.SHA256
			if err := (&source.Verifier{}).WithFile(ctx, grant.Source, f.Destination, existing, func(input *os.File) error {
				var err error
				packet, err = io.ReadAll(io.LimitReader(input, metasync.MaxXMPBytes+1))
				return err
			}); err != nil {
				return out, err
			}
			out.Current, err = metasync.ParseXMP(packet)
			if err != nil {
				return out, err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return out, err
		}
		merged, err := metasync.MergeXMP(packet, patch)
		if err != nil {
			return out, err
		}
		out.Proposed, err = metasync.ParseXMP(merged)
		if err != nil {
			return out, err
		}
		g.Packet = string(merged)
		g.NewBytes = int64(len(merged))
		hash := sha256.Sum256(merged)
		g.NewHash = hex.EncodeToString(hash[:])
		checked, err := (&source.Verifier{}).Verify(ctx, grant.Source, file.RelativePath, file.Signature, nil)
		if err != nil {
			return out, err
		}
		if checked.SHA256 != file.SHA256 {
			return out, catalog.ErrConflict
		}
		out.Prepared.Plan.Warnings = append(out.Prepared.Plan.Warnings, "Only the selected full-filename XMP sidecar is changed. ORF and other original image bytes remain unchanged; ambiguous conventional stem sidecars are not overwritten.")
	}
	f.Temporary = path.Join(path.Dir(f.Destination), ".piclib-sync-"+request.ID+".tmp")
	f.Recovery = path.Join(path.Dir(f.Destination), ".piclib-sync-"+request.ID+".original")
	f.UndoRecovery = path.Join(path.Dir(f.Destination), ".piclib-sync-"+request.ID+".edited")
	for _, name := range []string{f.Destination, f.Temporary, f.Recovery, f.Recovery + ".tmp", f.UndoRecovery, f.UndoRecovery + ".tmp", f.Temporary + ".undo"} {
		if len(path.Base(name)) > 255 || len(grant.Source.Path)+1+len(name) > 1023 {
			return out, fmt.Errorf("%w: metadata target exceeds safe filesystem path budget", catalog.ErrInvariant)
		}
	}
	state, err := grant.Source.InspectDestination(ctx, []string{f.Temporary, f.Recovery, f.Recovery + ".tmp", f.UndoRecovery, f.UndoRecovery + ".tmp", f.Temporary + ".undo"})
	if err != nil {
		return out, err
	}
	backupBytes := int64(0)
	if g.Existing != nil {
		backupBytes = g.Existing.Size
	}
	if state.ReadOnly || len(state.Collisions) > 0 || len(state.Issues) > 0 || g.NewBytes > state.AvailableBytes-backupBytes {
		return out, fmt.Errorf("%w: recovery/staging paths are occupied, unsafe, read-only or lack space", catalog.ErrConflict)
	}
	if g.Existing == nil {
		state, err := grant.Source.InspectDestination(ctx, []string{f.Destination})
		if err != nil {
			return out, err
		}
		if len(state.Collisions) > 0 || len(state.Issues) > 0 {
			return out, fmt.Errorf("%w: XMP destination has a case/normalization collision", catalog.ErrConflict)
		}
	}
	g.Prior, err = store.MetadataBaseline(ctx, file.ID, f.Destination)
	if err != nil {
		return out, err
	}
	if g.Prior != nil {
		out.ExternalChanged = g.Prior.SHA256 != g.ExistingHash
		out.CatalogChanged = string(g.Prior.Fields) != string(fields)
		if out.ExternalChanged {
			out.Prepared.Plan.Warnings = append(out.Prepared.Plan.Warnings, "External metadata bytes differ from the last successful synchronization baseline. Review all current/proposed values explicitly.")
		}
		if out.CatalogChanged {
			out.Prepared.Plan.Warnings = append(out.Prepared.Plan.Warnings, "Selected catalog fields differ from the previous synchronization baseline.")
		}
	}
	out.WriteApproved, err = store.WriteApproved(ctx, grant)
	if err != nil {
		return out, err
	}
	if !out.WriteApproved {
		out.Prepared.Plan.Warnings = append(out.Prepared.Plan.Warnings, "Read-only preview: separately approve this root for writes, then generate a fresh preview before applying.")
	}
	out.Prepared.Plan.Files = []catalog.OperationFile{f}
	out.Prepared.Plan.Metadata = g
	requestJSON, err := json.Marshal(request)
	if err != nil {
		return out, err
	}
	requestHash := sha256.Sum256(requestJSON)
	out.Prepared.RequestHash = hex.EncodeToString(requestHash[:])
	revision, err := store.CatalogRevision(ctx)
	if err != nil {
		return out, err
	}
	if revision != view.CatalogRevision {
		return out, catalog.ErrConflict
	}
	return out, nil
}

func catalogPatch(ctx context.Context, store *catalog.Store, file catalog.ObservedFile, view catalog.MetadataView, request Request) (patch metasync.Metadata, warnings []string, err error) {
	warnings = []string{}
	if request.Description {
		patch.Description = &view.Photo.Description
	}
	for _, field := range view.Fields {
		chosen := field.Name == "rating" && request.Rating || field.Name == "tags" && request.Tags || field.Name == "capture_date" && request.Date || field.Name == "location" && request.Location
		if !chosen {
			continue
		}
		if field.Issue != "" {
			return patch, warnings, fmt.Errorf("%w: resolve catalog %s before synchronization: %s", catalog.ErrConflict, field.Name, field.Issue)
		}
		if field.Selection.Value == nil || string(field.Selection.Value.Value) == "null" {
			warnings = append(warnings, "Catalog "+field.Name+" is unset; existing XMP value is preserved.")
			continue
		}
		switch field.Name {
		case "rating":
			var value int
			if err := json.Unmarshal(field.Selection.Value.Value, &value); err != nil {
				return patch, warnings, err
			}
			patch.Rating = &value
		case "tags":
			var value []string
			if err := json.Unmarshal(field.Selection.Value.Value, &value); err != nil {
				return patch, warnings, err
			}
			patch.Tags = &value
		case "location":
			var value catalog.Location
			if err := json.Unmarshal(field.Selection.Value.Value, &value); err != nil {
				return patch, warnings, err
			}
			if err := (catalog.MetadataEdit{Location: &value}).Validate(view.Library.Timezone); err != nil {
				return patch, warnings, err
			}
			if value.Latitude != nil {
				patch.Location = &metasync.Location{Latitude: *value.Latitude, Longitude: *value.Longitude}
			}
			if value.Altitude != nil || value.Place != "" || value.Country != "" || value.City != "" {
				warnings = append(warnings, "Only latitude/longitude are synchronized; country, city, place and altitude remain catalog-only. Existing unrelated XMP GPS properties are preserved.")
			}
		case "capture_date":
			if field.Date == nil || field.Date.Precision == "unknown" {
				warnings = append(warnings, "Unknown capture date is not invented in XMP.")
				continue
			}
			value := field.Date.Local
			if field.Date.UTC != nil && (field.Date.OffsetMinutes != nil || field.Date.Zone != "") {
				value = *field.Date.UTC
			}
			patch.Date = &value
		}
	}
	if request.Provenance {
		representation, err := store.Representation(ctx, file.RepresentationID)
		if err != nil {
			return patch, warnings, err
		}
		patch.Provenance = &metasync.Provenance{LibraryID: view.Library.UUID, PhotoID: string(file.PhotoID), VersionID: string(representation.VersionID), RepresentationID: string(file.RepresentationID)}
	}
	return patch, warnings, nil
}

func applyPatch(current, patch metasync.Metadata) metasync.Metadata {
	if patch.Description != nil {
		current.Description = patch.Description
	}
	if patch.Rating != nil {
		current.Rating = patch.Rating
	}
	if patch.Tags != nil {
		current.Tags = patch.Tags
	}
	if patch.Date != nil {
		current.Date = patch.Date
	}
	if patch.Location != nil {
		current.Location = patch.Location
	}
	if patch.Provenance != nil {
		current.Provenance = patch.Provenance
	}
	return current
}
