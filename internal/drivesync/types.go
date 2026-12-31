// Package drivesync implements bounded, explicitly reviewed Drive reconciliation.
// Remote names are presentation, never identity or filesystem authority.
package drivesync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/source"
)

const (
	MaxFiles                   = catalog.MaxDriveFiles
	MaxFileBytes         int64 = 128 << 20
	MaxRunBytes          int64 = 512 << 30
	JobKind                    = "drive-sync-v1"
	DefaultUploadWorkers             = 6
	MaxUploadWorkers                 = 16
	MinUploadBytesPerSec       int64 = 64 << 10
	MaxUploadBytesPerSec       int64 = 100 << 20
)

var (
	ErrReview       = errors.New("Drive sync requires a fresh reviewed plan")
	ErrDisconnected = errors.New("Drive account disconnected; reconnect and reconfirm selections")
	ErrUnsupported  = errors.New("unsupported Drive sync content or budget")
)

type Provider interface {
	Identity(context.Context) (driveprovider.Identity, error)
	GenerateID(context.Context) (string, error)
	CreateFolder(context.Context, string, string, string, string) (driveprovider.File, error)
	Get(context.Context, string) (driveprovider.File, error)
	ListAll(context.Context, string) ([]driveprovider.File, error)
	Upload(context.Context, driveprovider.UploadRequest) (driveprovider.File, error)
	Download(context.Context, string, string, int64) ([]byte, driveprovider.File, error)
	Rename(context.Context, string, string, string, string) (driveprovider.File, error)
	Trash(context.Context, string, string, string) (driveprovider.File, error)
}

type Config struct {
	Store                                     *catalog.Store
	Library, OAuthConfigPath, SecretDirectory string
	OAuthRedirectURI                          string
	HTTPClient                                *http.Client
	Operations                                *operations.Engine
	Inspect                                   func(context.Context, source.Root, string, source.Signature) (catalog.Extraction, error)
	Fault                                     func(string) error
}

type Privacy struct {
	OriginalMetadataConsent bool `json:"originalMetadataConsent"`
	Comments                bool `json:"comments"`
	Albums                  bool `json:"albums"`
	Relationships           bool `json:"relationships"`
	People                  bool `json:"people"`
	Tags                    bool `json:"tags"`
	BackupCatalog           bool `json:"backupCatalog"`
}
type Selection struct {
	ID       string     `json:"id"`
	RootID   catalog.ID `json:"rootId"`
	Subpath  string     `json:"subpath"`
	FolderID string     `json:"folderId"`
	Account  string     `json:"account"`
	Enabled  bool       `json:"enabled"`
	State    string     `json:"state"`
	Privacy
	RootRevision       int64               `json:"rootRevision"`
	Ancestors          []string            `json:"ancestors,omitempty"`
	Baseline           map[string]Baseline `json:"-"`
	ManifestID         string              `json:"-"`
	ManifestETag       string              `json:"-"`
	Generation         int64               `json:"generation"`
	VerifiedAt         string              `json:"verifiedAt"`
	CatalogBackupAt    string              `json:"catalogBackupAt,omitempty"`
	CatalogBackupBytes int64               `json:"catalogBackupBytes,omitempty"`
	Superseded         []catalog.ID        `json:"-"`
	revision           int64
}

// selectionDisk deliberately separates private operational mappings from DTOs.
type selectionDisk struct {
	Selection
	Baselines        map[string]Baseline `json:"baselines"`
	Manifest         string              `json:"manifest"`
	ManifestRevision string              `json:"manifestRevision"`
	Superseded       []catalog.ID        `json:"superseded,omitempty"`
}
type Baseline struct {
	Key, Path, RemoteID, Hash, MetadataHash, RemoteName string
	File, Photo, Version                                catalog.ID
	Tombstone                                           bool
	Bytes                                               int64
	Metadata                                            *Metadata
}

// ByteBreakdown returns (alreadySyncedBytes, outstandingTransferBytes) for the
// plan. When Items are present, it computes exact totals (excluding explicitly
// skipped items when Approval decisions exist); for summarized plans whose
// Items were stripped, it returns the stored breakdown fields.
func (p Plan) ByteBreakdown() (synced, transfer int64) {
	if len(p.Items) == 0 {
		if p.TransferBytes > 0 || p.SyncedBytes > 0 {
			return p.SyncedBytes, p.TransferBytes
		}
		return 0, p.Bytes
	}
	var decisions map[string]string
	if p.Approval != nil && len(p.Approval.Decisions) > 0 {
		decisions = make(map[string]string, len(p.Approval.Decisions))
		for _, d := range p.Approval.Decisions {
			decisions[d.Key] = d.Choice
		}
	}
	for _, item := range p.Items {
		if item.Classification == "in_sync" {
			synced += item.Bytes
			continue
		}
		if decisions != nil {
			if choice, ok := decisions[item.Key]; ok && (choice == "skip" || choice == "verify") {
				continue
			}
		}
		transfer += item.Bytes
	}
	return synced, transfer
}

type Item struct {
	Key                string                `json:"key"`
	Path               string                `json:"path"`
	Classification     string                `json:"classification"`
	LocalHash          string                `json:"localHash"`
	RemoteHash         string                `json:"remoteHash"`
	RemoteID           string                `json:"remoteId"`
	Choices            []string              `json:"choices"`
	Bytes              int64                 `json:"bytes"`
	LocalMetadataHash  string                `json:"localMetadataHash"`
	RemoteMetadataHash string                `json:"remoteMetadataHash"`
	OutgoingMetadata   *Metadata             `json:"outgoingMetadata,omitempty"`
	IncomingMetadata   *Metadata             `json:"incomingMetadata,omitempty"`
	FieldChanges       []FieldChange         `json:"fieldChanges"`
	Local              *catalog.PlanningFile `json:"-"`
	Remote             *driveprovider.File   `json:"-"`
	Metadata           *Metadata             `json:"-"`
	LocalMetadata      *Metadata             `json:"-"`
	Baseline           *Baseline             `json:"-"`
}
type FieldChange struct {
	Field          string `json:"field"`
	Classification string `json:"classification"`
}
type itemDisk struct {
	Item
	LocalFile       *catalog.PlanningFile `json:"localFile,omitempty"`
	RemoteFile      *driveprovider.File   `json:"remoteFile,omitempty"`
	Incoming        *Metadata             `json:"incoming,omitempty"`
	Outgoing        *Metadata             `json:"outgoing,omitempty"`
	Common          *Baseline             `json:"common,omitempty"`
	IncomingSameOut bool                  `json:"incomingSameOut,omitempty"`
	CommonSameOut   bool                  `json:"commonSameOut,omitempty"`
	CommonSameIn    bool                  `json:"commonSameIn,omitempty"`
}
type Decision struct {
	Key    string `json:"key"`
	Choice string `json:"choice"`
}
type ApplyRequest struct {
	ID             string     `json:"id"`
	Snapshot       string     `json:"snapshot"`
	Confirmed      bool       `json:"confirmed"`
	ApproveDeletes bool       `json:"approveDeletes"`
	ApproveRenames bool       `json:"approveRenames"`
	Decisions      []Decision `json:"decisions"`
}
type Progress struct {
	Intent            string    `json:",omitempty"`
	RemoteID          string    `json:",omitempty"`
	OperationID       string    `json:",omitempty"`
	UploadID          string    `json:",omitempty"`
	State             string    `json:",omitempty"`
	Bytes             int64     `json:",omitempty"`
	Result            *Baseline `json:",omitempty"`
	Extra             *Baseline `json:",omitempty"`
	Metadata          *Metadata `json:",omitempty"`
	ExtraMetadata     *Metadata `json:",omitempty"`
	ExpectedHash      string    `json:",omitempty"`
	WireHash          string    `json:",omitempty"`
	ResultMetaSameOut bool      `json:",omitempty"`
	MetaSameResult    bool      `json:",omitempty"`
}
type Plan struct {
	ID                string              `json:"id"`
	SelectionID       string              `json:"selectionId"`
	Snapshot          string              `json:"snapshot"`
	State             string              `json:"state"`
	Items             []Item              `json:"items"`
	Warnings          []string            `json:"warnings"`
	Bytes             int64               `json:"bytes"`
	SyncedBytes       int64               `json:"syncedBytes,omitempty"`
	TransferBytes     int64               `json:"transferBytes,omitempty"`
	VerifiedAt        string              `json:"verifiedAt"`
	ProcessedBytes    int64               `json:"processedBytes"`
	Error             string              `json:"error,omitempty"`
	RetryAt           string              `json:"retryAt,omitempty"`
	JobID             catalog.ID          `json:"jobId,omitempty"`
	LivePhase         string              `json:"-"`
	LiveDetail        string              `json:"-"`
	LiveFilesDone     int                 `json:"-"`
	LiveFilesTotal    int                 `json:"-"`
	LiveCurrentFile   string              `json:"-"`
	Epoch             int64               `json:"-"`
	SelectionRevision int64               `json:"-"`
	CatalogRevision   int64               `json:"-"`
	Manifest          *Manifest           `json:"-"`
	ManifestETag      string              `json:"-"`
	ManifestID        string              `json:"-"`
	ManifestHash      string              `json:"-"`
	Approval          *ApplyRequest       `json:"-"`
	Progress          map[string]Progress `json:"-"`
	Actor             catalog.Principal   `json:"-"`
	revision          int64
}
type planDisk struct {
	Plan
	Entries                                []itemDisk
	AccountEpoch, SelectionRev, CatalogRev int64
	RemoteManifest                         *Manifest `json:",omitempty"`
	RemoteManifestETag, RemoteManifestID   string
	RemoteManifestHash                     string
	Approved                               *ApplyRequest
	Checkpoints                            map[string]Progress
	Principal                              catalog.Principal
}
type account struct {
	ID            string         `json:"id"`
	Connected     bool           `json:"connected"`
	Epoch             int64          `json:"epoch"`
	Folders           []folderIntent `json:"folders,omitempty"`
	MyDriveRoot       string         `json:"myDriveRoot,omitempty"`
	UploadWorkers     int            `json:"uploadWorkers,omitempty"`
	UploadBytesPerSec int64          `json:"uploadBytesPerSec,omitempty"`
}
type Status struct {
	Configured        bool        `json:"configured"`
	Connected         bool        `json:"connected"`
	Account           string      `json:"account"`
	UploadWorkers     int         `json:"uploadWorkers"`
	MaxUploadWorkers  int         `json:"maxUploadWorkers"`
	UploadBytesPerSec int64       `json:"uploadBytesPerSec"`
	Selections        []Selection `json:"selections"`
	Plans            []Plan      `json:"plans"`
	Limits           Limits      `json:"limits"`
	Warnings         []string    `json:"warnings"`
}
type Limits struct {
	Files     int   `json:"files"`
	FileBytes int64 `json:"fileBytes"`
	RunBytes  int64 `json:"runBytes"`
}
type pendingFlow struct {
	flow     *driveprovider.Flow
	binding  string
	actor    catalog.ID
	revision int64
	expires  time.Time
	callback url.Values
	receipt  string
	epoch    int64
}
type LiveActivity struct {
	Phase       string
	Detail      string
	FilesDone   int
	FilesTotal  int
	CurrentFile string
}
type Service struct {
	cfg           Config
	admission     sync.Mutex
	mu            sync.Mutex
	work          chan struct{}
	closed        bool
	oauth         *driveprovider.OAuth
	session       *driveprovider.Session
	provider      Provider
	flows         map[string]pendingFlow
	running       map[string]context.CancelFunc
	selectionRuns map[string]string
	liveBytes     map[string]int64
	liveActivity  map[string]LiveActivity
	planSummaries map[string]Plan
	summariesInit bool
}

type Manifest struct {
	Version     int            `json:"version"`
	Namespace   string         `json:"namespace"`
	SelectionID string         `json:"selectionId"`
	Generation  int64          `json:"generation"`
	Items       []ManifestItem `json:"items"`
	ParentID    string         `json:"parentId,omitempty"`
	ParentHash  string         `json:"parentHash,omitempty"`
}
type ManifestItem struct {
	Key, Path, RemoteID, SHA256 string
	Bytes                       int64
	Metadata                    Metadata
	Tombstone                   bool
}
type Metadata struct {
	Comments []SyncComment `json:"comments,omitempty"`
	Albums   []SyncAlbum   `json:"albums,omitempty"`
	Version  *SyncVersion  `json:"version,omitempty"`
	People   []SyncFace    `json:"people,omitempty"`
	Tags     *[]SyncTag    `json:"tags,omitempty"`
}
type SyncTag struct{ ID, Label string }
type SyncComment struct {
	ID, Source, Format, Author string
	Deleted                    bool
	VersionScoped              bool
}
type SyncAlbum struct{ ID, Name, Description string }
type SyncVersion struct {
	Photo, Version, Title   string
	Preferred               bool
	Representation          string
	Role                    string
	Position                int
	PreferredRepresentation bool
}
type SyncFace struct {
	ID, Person, Name, State string
	Region                  json.RawMessage
}
