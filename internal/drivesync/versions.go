package drivesync

import "github.com/otuschhoff/piclib/internal/catalog"

func adjustRelatedVersions(p *Plan, photo, version, file catalog.ID, in SyncVersion) {
	adjust := func(b *Baseline, m *Metadata) {
		if b == nil || m == nil || m.Version == nil || b.Photo != photo {
			return
		}
		v := *m.Version
		if in.Preferred {
			v.Preferred = b.Version == version
		}
		if b.Version == version {
			v.Title = in.Title
			if in.Position > 0 {
				v.Position = in.Position
			}
			if in.PreferredRepresentation {
				v.PreferredRepresentation = b.File == file
			}
		}
		m.Version = &v
		b.Metadata = m
		b.MetadataHash = digest(*m)
	}
	for key, c := range p.Progress {
		adjust(c.Result, c.Metadata)
		adjust(c.Extra, c.ExtraMetadata)
		p.Progress[key] = c
	}
}
