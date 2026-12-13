package operations

import (
	"context"
	"fmt"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type CloneDedupePair struct {
	Keeper catalog.ObservedFile
	Target catalog.ObservedFile
}

type CloneDedupeRequest struct {
	RequestID   string
	Items       []CloneDedupePair
	ByteCompare bool
}

type CloneDedupeOutcome struct {
	KeeperID string `json:"keeperId"`
	TargetID string `json:"targetId"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
	Status   string `json:"status"`
	Error    string `json:"error"`
}

type CloneDedupeResult struct {
	ID             string               `json:"id"`
	ClonedCount    int                  `json:"clonedCount"`
	FailedCount    int                  `json:"failedCount"`
	ReclaimedBytes int64                `json:"reclaimedBytes"`
	Items          []CloneDedupeOutcome `json:"items"`
}

func (e *Engine) CloneDeduplicate(ctx context.Context, req CloneDedupeRequest) (CloneDedupeResult, error) {
	if len(req.Items) < 1 || len(req.Items) > 1000 {
		return CloneDedupeResult{}, fmt.Errorf("%w: between 1 and 1000 duplicate pairs required", catalog.ErrInvariant)
	}
	res := CloneDedupeResult{
		ID:    req.RequestID,
		Items: make([]CloneDedupeOutcome, 0, len(req.Items)),
	}
	for _, pair := range req.Items {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		k, f := pair.Keeper, pair.Target
		outcome := CloneDedupeOutcome{
			KeeperID: string(k.ID),
			TargetID: string(f.ID),
			Path:     f.RelativePath,
			Bytes:    f.SizeBytes,
			Status:   "failed",
		}
		if k.ID == f.ID || k.SHA256 != f.SHA256 || k.SizeBytes != f.SizeBytes || k.Status != "present" || f.Status != "present" {
			outcome.Error = "pair is not two distinct present exact duplicates"
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		targetRoot, err := e.Store.CheckRootWriteAuthority(ctx, f.RootID)
		if err != nil {
			outcome.Error = operationDetail(err)
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		keeperRoot, err := e.Store.AuthorizedRoot(ctx, k.RootID)
		if err != nil || !keeperRoot.Active {
			if err == nil {
				err = fmt.Errorf("keeper root is not active")
			}
			outcome.Error = operationDetail(err)
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		if req.ByteCompare {
			if err := compareAndHashCopies(ctx, keeperRoot.Source, k.RelativePath, k.Signature, targetRoot.Source, f.RelativePath, f.Signature, f.SHA256); err != nil {
				outcome.Error = operationDetail(err)
				res.FailedCount++
				res.Items = append(res.Items, outcome)
				continue
			}
		}
		permit := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			_, err := e.Store.CheckRootWriteAuthority(ctx, f.RootID)
			return err
		}
		newSig, err := targetRoot.Source.CloneDeduplicate(ctx, keeperRoot.Source, k.RelativePath, k.Signature, f.RelativePath, f.Signature, f.SHA256, req.RequestID, permit)
		if err != nil {
			outcome.Error = operationDetail(err)
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		if err := e.Store.UpdateClonedFileSignature(ctx, f.ID, f.Revision, newSig); err != nil {
			outcome.Error = operationDetail(err)
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		outcome.Status = "cloned"
		res.ClonedCount++
		res.ReclaimedBytes += f.SizeBytes
		res.Items = append(res.Items, outcome)
	}
	return res, nil
}
