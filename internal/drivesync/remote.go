package drivesync

import (
	"context"
	"slices"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

type revisionDownloader interface {
	DownloadRevision(context.Context, driveprovider.File, int64) ([]byte, driveprovider.File, error)
}

func sameRemote(a, b driveprovider.File) bool {
	ap, bp := slices.Clone(a.Parents), slices.Clone(b.Parents)
	slices.Sort(ap)
	slices.Sort(bp)
	return a.ID == b.ID && a.Version == b.Version && a.HeadRevisionID == b.HeadRevisionID && a.ETag == b.ETag && a.Name == b.Name && a.MIMEType == b.MIMEType && a.Size == b.Size && a.MD5Checksum == b.MD5Checksum && a.SHA256Checksum == b.SHA256Checksum && a.Trashed == b.Trashed && a.DriveID == b.DriveID && a.OwnedByMe == b.OwnedByMe && slices.Equal(ap, bp) && digest(a.AppProperties) == digest(b.AppProperties)
}

func downloadRemote(ctx context.Context, p Provider, expected driveprovider.File, max int64) ([]byte, driveprovider.File, error) {
	if expected.HeadRevisionID != "" {
		if immutable, ok := p.(revisionDownloader); ok {
			return immutable.DownloadRevision(ctx, expected, max)
		}
	}
	if expected.ETag == "" {
		return nil, driveprovider.File{}, ErrUnsupported
	}
	return p.Download(ctx, expected.ID, expected.ETag, max)
}
