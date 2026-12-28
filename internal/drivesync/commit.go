package drivesync

import (
	"context"
	"encoding/json"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func planDocument(p *Plan) planDisk {
	entries := make([]itemDisk, 0, len(p.Items))
	outHashByKey := make(map[string]string, len(p.Items))
	for _, i := range p.Items {
		item := i
		// OutgoingMetadata and IncomingMetadata mirror LocalMetadata/Metadata;
		// omit them from the embedded Item and restore on decode.
		item.OutgoingMetadata = nil
		item.IncomingMetadata = nil

		outgoing := i.LocalMetadata
		incoming := i.Metadata
		incomingSameOut := false
		if outgoing != nil && i.LocalMetadataHash != "" {
			outHashByKey[i.Key] = i.LocalMetadataHash
			if incoming != nil && i.RemoteMetadataHash == i.LocalMetadataHash {
				incoming = nil
				incomingSameOut = true
			}
		}

		var common *Baseline
		commonSameOut := false
		commonSameIn := false
		if i.Baseline != nil {
			b := *i.Baseline
			if b.Metadata != nil && b.MetadataHash != "" {
				if outgoing != nil && b.MetadataHash == i.LocalMetadataHash {
					b.Metadata = nil
					commonSameOut = true
				} else if i.Metadata != nil && b.MetadataHash == i.RemoteMetadataHash {
					b.Metadata = nil
					commonSameIn = true
				}
			}
			common = &b
		}

		entries = append(entries, itemDisk{
			Item:            item,
			LocalFile:       i.Local,
			RemoteFile:      i.Remote,
			Incoming:        incoming,
			Outgoing:        outgoing,
			Common:          common,
			IncomingSameOut: incomingSameOut,
			CommonSameOut:   commonSameOut,
			CommonSameIn:    commonSameIn,
		})
	}

	var checkpoints map[string]Progress
	if len(p.Progress) > 0 {
		checkpoints = make(map[string]Progress, len(p.Progress))
		for key, cp := range p.Progress {
			if cp.Result != nil && cp.Result.Metadata != nil {
				res := *cp.Result
				if cp.Metadata != nil && (cp.Metadata == res.Metadata || (res.MetadataHash != "" && digest(*cp.Metadata) == res.MetadataHash)) {
					cp.Metadata = nil
					cp.MetaSameResult = true
				}
				if outHash := outHashByKey[key]; outHash != "" && res.MetadataHash == outHash {
					res.Metadata = nil
					cp.ResultMetaSameOut = true
				}
				cp.Result = &res
			}
			checkpoints[key] = cp
		}
	}

	header := *p
	header.Items = nil
	// RemoteManifest is omitted from persisted plans; Run() re-verifies the
	// immutable remote manifest chain by ManifestID/ManifestHash and hydrates it.
	d := planDisk{
		Plan:               header,
		Entries:            entries,
		AccountEpoch:       p.Epoch,
		SelectionRev:       p.SelectionRevision,
		CatalogRev:         p.CatalogRevision,
		RemoteManifestETag: p.ManifestETag,
		RemoteManifestID:   p.ManifestID,
		RemoteManifestHash: p.ManifestHash,
		Approved:           p.Approval,
		Checkpoints:        checkpoints,
		Principal:          p.Actor,
	}
	d.Principal.Hash = ""
	return d
}
func selectionDocument(s *Selection) selectionDisk {
	return selectionDisk{Selection: *s, Baselines: s.Baseline, Manifest: s.ManifestID, ManifestRevision: s.ManifestETag, Superseded: s.Superseded}
}

func (s *Service) commitVerified(ctx context.Context, sel *Selection, p *Plan) error {
	selection, err := json.Marshal(selectionDocument(sel))
	if err != nil {
		return err
	}
	toSave := *p
	compactTerminalPlan(&toSave)
	plan, err := json.Marshal(planDocument(&toSave))
	if err != nil {
		return err
	}
	if err := s.cfg.Store.CommitDriveVerification(ctx, sel.Account, p.Epoch, sel.RootID, sel.RootRevision, catalog.DriveRecord{Kind: "selection", ID: sel.ID, Revision: sel.revision, Data: selection}, catalog.DriveRecord{Kind: "plan", ID: p.ID, Revision: p.revision, Data: plan}); err != nil {
		return err
	}
	sel.revision++
	p.revision++
	s.cachePlanSummary(toSave)
	return nil
}
