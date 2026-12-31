package runtimehost

import (
	"encoding/json"
	"strconv"

	"github.com/otuschhoff/piclib/internal/drivesync"
	"github.com/otuschhoff/piclib/internal/geometry"
)

// Drive DTOs deliberately copy only display fields. Operational records cannot
// become UI contracts through reflection or a future added catalog field.
type DriveStatusDTO struct {
	Configured        bool                `json:"configured"`
	Connected         bool                `json:"connected"`
	Account           string              `json:"account"`
	UploadWorkers     int                 `json:"uploadWorkers"`
	MaxUploadWorkers  int                 `json:"maxUploadWorkers"`
	UploadBytesPerSec string              `json:"uploadBytesPerSec"`
	Selections        []DriveSelectionDTO `json:"selections"`
	Plans            []DrivePlanDTO      `json:"plans"`
	Limits           DriveLimitsDTO      `json:"limits"`
	Warnings         []string            `json:"warnings"`
}
type DriveLimitsDTO struct {
	Files     int    `json:"files"`
	FileBytes string `json:"fileBytes"`
	RunBytes  string `json:"runBytes"`
}
type DriveSelectionDTO struct {
	ID                      string `json:"id"`
	RootID                  string `json:"rootId"`
	Subpath                 string `json:"subpath"`
	FolderID                string `json:"folderId"`
	Account                 string `json:"account"`
	Enabled                 bool   `json:"enabled"`
	State                   string `json:"state"`
	OriginalMetadataConsent bool   `json:"originalMetadataConsent"`
	Comments                bool   `json:"comments"`
	Albums                  bool   `json:"albums"`
	Relationships           bool   `json:"relationships"`
	People                  bool   `json:"people"`
	Tags                    bool   `json:"tags"`
	BackupCatalog           bool   `json:"backupCatalog"`
	RootRevision            string `json:"rootRevision"`
	Generation              string `json:"generation"`
	VerifiedAt              string `json:"verifiedAt"`
	CatalogBackupAt         string `json:"catalogBackupAt"`
	CatalogBackupBytes      string `json:"catalogBackupBytes"`
}
type DrivePlanDTO struct {
	ID              string         `json:"id"`
	SelectionID     string         `json:"selectionId"`
	Snapshot        string         `json:"snapshot"`
	State           string         `json:"state"`
	Items           []DriveItemDTO `json:"items"`
	Warnings        []string       `json:"warnings"`
	Bytes           string         `json:"bytes"`
	SyncedBytes     string         `json:"syncedBytes"`
	TransferBytes   string         `json:"transferBytes"`
	VerifiedAt      string         `json:"verifiedAt"`
	ProcessedBytes  string         `json:"processedBytes"`
	Error           string         `json:"error"`
	RetryAt         string         `json:"retryAt"`
	JobID           string         `json:"jobId"`
	LivePhase       string         `json:"livePhase"`
	LiveDetail      string         `json:"liveDetail"`
	LiveFilesDone   int            `json:"liveFilesDone"`
	LiveFilesTotal  int            `json:"liveFilesTotal"`
	LiveCurrentFile string         `json:"liveCurrentFile"`
}
type DriveItemDTO struct {
	Key                string                `json:"key"`
	Path               string                `json:"path"`
	Classification     string                `json:"classification"`
	LocalHash          string                `json:"localHash"`
	RemoteHash         string                `json:"remoteHash"`
	RemoteID           string                `json:"remoteId"`
	Choices            []string              `json:"choices"`
	Bytes              string                `json:"bytes"`
	LocalMetadataHash  string                `json:"localMetadataHash"`
	RemoteMetadataHash string                `json:"remoteMetadataHash"`
	OutgoingMetadata   DriveMetadataDTO      `json:"outgoingMetadata"`
	IncomingMetadata   DriveMetadataDTO      `json:"incomingMetadata"`
	FieldChanges       []DriveFieldChangeDTO `json:"fieldChanges"`
}
type DriveFieldChangeDTO struct {
	Field          string `json:"field"`
	Classification string `json:"classification"`
}
type DriveDecisionDTO struct {
	Key    string `json:"key"`
	Choice string `json:"choice"`
}
type DriveMetadataDTO struct {
	Comments     []DriveCommentDTO `json:"comments"`
	Albums       []DriveAlbumDTO   `json:"albums"`
	Version      DriveVersionDTO   `json:"version"`
	People       []DriveFaceDTO    `json:"people"`
	Tags         []DriveTagDTO     `json:"tags"`
	TagsIncluded bool              `json:"tagsIncluded"`
}
type DriveTagDTO struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type DriveCommentDTO struct {
	ID            string `json:"id"`
	Source        string `json:"source"`
	Format        string `json:"format"`
	Author        string `json:"author"`
	Deleted       bool   `json:"deleted"`
	VersionScoped bool   `json:"versionScoped"`
}
type DriveAlbumDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}
type DriveVersionDTO struct {
	Present                 bool   `json:"present"`
	Photo                   string `json:"photo"`
	Version                 string `json:"version"`
	Title                   string `json:"title"`
	Preferred               bool   `json:"preferred"`
	Representation          string `json:"representation"`
	Role                    string `json:"role"`
	Position                string `json:"position"`
	PreferredRepresentation bool   `json:"preferredRepresentation"`
}
type DriveFaceDTO struct {
	ID     string         `json:"id"`
	Person string         `json:"person"`
	Name   string         `json:"name"`
	State  string         `json:"state"`
	Region DriveRegionDTO `json:"region"`
}
type DriveRegionDTO struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

func driveStatusView(s drivesync.Status) DriveStatusDTO {
	// Status is polled every 2s while syncing; omit per-item arrays from historical
	// plans so status responses stay ~1 KB instead of tens of megabytes.
	plans := make([]DrivePlanDTO, 0, len(s.Plans))
	for _, p := range s.Plans {
		synced, transfer := p.ByteBreakdown()
		plans = append(plans, DrivePlanDTO{ID: p.ID, SelectionID: p.SelectionID, Snapshot: p.Snapshot, State: p.State, Items: []DriveItemDTO{}, Warnings: append([]string{}, p.Warnings...), Bytes: strconv.FormatInt(p.Bytes, 10), SyncedBytes: strconv.FormatInt(synced, 10), TransferBytes: strconv.FormatInt(transfer, 10), VerifiedAt: p.VerifiedAt, ProcessedBytes: strconv.FormatInt(p.ProcessedBytes, 10), Error: p.Error, RetryAt: p.RetryAt, JobID: string(p.JobID), LivePhase: p.LivePhase, LiveDetail: p.LiveDetail, LiveFilesDone: p.LiveFilesDone, LiveFilesTotal: p.LiveFilesTotal, LiveCurrentFile: p.LiveCurrentFile})
	}
	return DriveStatusDTO{Configured: s.Configured, Connected: s.Connected, Account: s.Account, UploadWorkers: s.UploadWorkers, MaxUploadWorkers: s.MaxUploadWorkers, UploadBytesPerSec: strconv.FormatInt(s.UploadBytesPerSec, 10), Selections: driveSelectionsView(s.Selections), Plans: plans, Limits: DriveLimitsDTO{Files: s.Limits.Files, FileBytes: strconv.FormatInt(s.Limits.FileBytes, 10), RunBytes: strconv.FormatInt(s.Limits.RunBytes, 10)}, Warnings: append([]string{}, s.Warnings...)}
}

func driveSelectionsView(in []drivesync.Selection) []DriveSelectionDTO {
	out := make([]DriveSelectionDTO, 0, len(in))
	for _, s := range in {
		out = append(out, driveSelectionView(s))
	}
	return out
}

func driveSelectionView(s drivesync.Selection) DriveSelectionDTO {
	return DriveSelectionDTO{ID: s.ID, RootID: string(s.RootID), Subpath: s.Subpath, FolderID: s.FolderID, Account: s.Account, Enabled: s.Enabled, State: s.State, OriginalMetadataConsent: s.OriginalMetadataConsent, Comments: s.Comments, Albums: s.Albums, Relationships: s.Relationships, People: s.People, Tags: s.Tags, BackupCatalog: s.BackupCatalog, RootRevision: strconv.FormatInt(s.RootRevision, 10), Generation: strconv.FormatInt(s.Generation, 10), VerifiedAt: s.VerifiedAt, CatalogBackupAt: s.CatalogBackupAt, CatalogBackupBytes: strconv.FormatInt(s.CatalogBackupBytes, 10)}
}

func drivePlansView(in []drivesync.Plan) []DrivePlanDTO {
	out := make([]DrivePlanDTO, 0, len(in))
	for _, p := range in {
		out = append(out, drivePlanView(p))
	}
	return out
}

func drivePlanView(p drivesync.Plan) DrivePlanDTO {
	synced, transfer := p.ByteBreakdown()
	out := DrivePlanDTO{ID: p.ID, SelectionID: p.SelectionID, Snapshot: p.Snapshot, State: p.State, Items: []DriveItemDTO{}, Warnings: append([]string{}, p.Warnings...), Bytes: strconv.FormatInt(p.Bytes, 10), SyncedBytes: strconv.FormatInt(synced, 10), TransferBytes: strconv.FormatInt(transfer, 10), VerifiedAt: p.VerifiedAt, ProcessedBytes: strconv.FormatInt(p.ProcessedBytes, 10), Error: p.Error, RetryAt: p.RetryAt, JobID: string(p.JobID), LivePhase: p.LivePhase, LiveDetail: p.LiveDetail, LiveFilesDone: p.LiveFilesDone, LiveFilesTotal: p.LiveFilesTotal, LiveCurrentFile: p.LiveCurrentFile}
	for _, i := range p.Items {
		item := DriveItemDTO{Key: i.Key, Path: i.Path, Classification: i.Classification, LocalHash: i.LocalHash, RemoteHash: i.RemoteHash, RemoteID: i.RemoteID, Choices: append([]string{}, i.Choices...), Bytes: strconv.FormatInt(i.Bytes, 10), LocalMetadataHash: i.LocalMetadataHash, RemoteMetadataHash: i.RemoteMetadataHash, OutgoingMetadata: driveMetadataView(i.OutgoingMetadata), IncomingMetadata: driveMetadataView(i.IncomingMetadata), FieldChanges: []DriveFieldChangeDTO{}}
		for _, f := range i.FieldChanges {
			item.FieldChanges = append(item.FieldChanges, DriveFieldChangeDTO{Field: f.Field, Classification: f.Classification})
		}
		out.Items = append(out.Items, item)
	}
	return out
}

func driveMetadataView(m *drivesync.Metadata) DriveMetadataDTO {
	out := DriveMetadataDTO{Comments: []DriveCommentDTO{}, Albums: []DriveAlbumDTO{}, People: []DriveFaceDTO{}, Tags: []DriveTagDTO{}}
	if m == nil {
		return out
	}
	if m.Tags != nil {
		out.TagsIncluded = true
		for _, tag := range *m.Tags {
			out.Tags = append(out.Tags, DriveTagDTO{tag.ID, tag.Label})
		}
	}
	for _, c := range m.Comments {
		out.Comments = append(out.Comments, DriveCommentDTO{ID: c.ID, Source: c.Source, Format: c.Format, Author: c.Author, Deleted: c.Deleted, VersionScoped: c.VersionScoped})
	}
	for _, a := range m.Albums {
		out.Albums = append(out.Albums, DriveAlbumDTO{ID: a.ID, Name: a.Name, Description: a.Description})
	}
	if m.Version != nil {
		out.Version = DriveVersionDTO{Present: true, Photo: m.Version.Photo, Version: m.Version.Version, Title: m.Version.Title, Preferred: m.Version.Preferred, Representation: m.Version.Representation, Role: m.Version.Role, Position: strconv.Itoa(m.Version.Position), PreferredRepresentation: m.Version.PreferredRepresentation}
	}
	for _, f := range m.People {
		var r geometry.Rect
		if json.Unmarshal(f.Region, &r) != nil {
			continue
		}
		out.People = append(out.People, DriveFaceDTO{ID: f.ID, Person: f.Person, Name: f.Name, State: f.State, Region: DriveRegionDTO{X: r.X, Y: r.Y, W: r.W, H: r.H}})
	}
	return out
}
