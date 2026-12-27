package drivesync

import (
	"context"
	"encoding/json"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func planDocument(p *Plan) planDisk {
	entries := make([]itemDisk, 0, len(p.Items))
	for _, i := range p.Items {
		entries = append(entries, itemDisk{Item: i, LocalFile: i.Local, RemoteFile: i.Remote, Incoming: i.Metadata, Outgoing: i.LocalMetadata, Common: i.Baseline})
	}
	d := planDisk{Plan: *p, Entries: entries, AccountEpoch: p.Epoch, SelectionRev: p.SelectionRevision, CatalogRev: p.CatalogRevision, RemoteManifest: p.Manifest, RemoteManifestETag: p.ManifestETag, RemoteManifestID: p.ManifestID, RemoteManifestHash: p.ManifestHash, Approved: p.Approval, Checkpoints: p.Progress, Principal: p.Actor}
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
