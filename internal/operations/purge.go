package operations

import (
	"context"
	"fmt"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/source"
)

type PurgeRecoveryItemRequest struct {
	OperationID string
	Ordinal     int
}

type PurgeRecoveryRequest struct {
	RequestID             string
	Mode                  string
	Items                 []PurgeRecoveryItemRequest
	OverrideCoolingOff    bool
	AllowUnverifiedKeeper bool
}

type PurgeRecoveryItemOutcome struct {
	OperationID string `json:"operationId"`
	Ordinal     int    `json:"ordinal"`
	Path        string `json:"path"`
	Bytes       int64  `json:"bytes"`
	Status      string `json:"status"`
	Error       string `json:"error"`
}

type PurgeRecoveryResult struct {
	ID             string                     `json:"id"`
	Mode           string                     `json:"mode"`
	PurgedCount    int                        `json:"purgedCount"`
	FailedCount    int                        `json:"failedCount"`
	ReclaimedBytes int64                      `json:"reclaimedBytes"`
	Items          []PurgeRecoveryItemOutcome `json:"items"`
}

func (e *Engine) hasReachableLiveKeeper(ctx context.Context, hash string, rootCache map[catalog.ID]catalog.AuthorizedRoot) (bool, error) {
	keepers, err := e.Store.LiveKeepersForHash(ctx, hash)
	if err != nil {
		return false, err
	}
	for _, k := range keepers {
		r, ok := rootCache[k.RootID]
		if !ok {
			loaded, err := e.Store.AuthorizedRoot(ctx, k.RootID)
			if err != nil {
				continue
			}
			r = loaded
			rootCache[k.RootID] = r
		}
		if !r.Active {
			continue
		}
		current, err := r.Source.Inspect(k.RelativePath)
		if err != nil {
			continue
		}
		if source.Matches(current, k.Signature) {
			return true, nil
		}
		if current.Size == k.SizeBytes {
			v, err := (&source.Verifier{}).Verify(ctx, r.Source, k.RelativePath, current, nil)
			if err == nil && v.SHA256 == hash {
				return true, nil
			}
		}
	}
	return false, nil
}

func (e *Engine) PurgeRecovery(ctx context.Context, req PurgeRecoveryRequest) (PurgeRecoveryResult, error) {
	if req.Mode != "trash" && req.Mode != "unlink" {
		return PurgeRecoveryResult{}, fmt.Errorf("%w: purge mode must be trash or unlink", catalog.ErrInvariant)
	}
	if len(req.Items) < 1 || len(req.Items) > 1000 {
		return PurgeRecoveryResult{}, fmt.Errorf("%w: between 1 and 1000 recovery items required", catalog.ErrInvariant)
	}
	res := PurgeRecoveryResult{
		ID:    req.RequestID,
		Mode:  req.Mode,
		Items: make([]PurgeRecoveryItemOutcome, 0, len(req.Items)),
	}
	keeperRootCache := map[catalog.ID]catalog.AuthorizedRoot{}
	seen := map[string]bool{}
	for _, sel := range req.Items {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		key := fmt.Sprintf("%s:%d", sel.OperationID, sel.Ordinal)
		if seen[key] {
			continue
		}
		seen[key] = true

		outcome := PurgeRecoveryItemOutcome{
			OperationID: sel.OperationID,
			Ordinal:     sel.Ordinal,
			Status:      "failed",
		}
		item, err := e.Store.RecoveryItem(ctx, sel.OperationID, sel.Ordinal)
		if err != nil {
			outcome.Error = operationDetail(err)
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		outcome.Path = item.OriginalPath
		outcome.Bytes = item.SizeBytes

		root, err := e.Store.CheckRootWriteAuthority(ctx, item.RootID)
		if err != nil {
			outcome.Error = operationDetail(err)
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		if !item.Eligible30d && !req.OverrideCoolingOff {
			outcome.Error = "cooling_off_active: recovery file is within the 30-day cooling-off window"
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		hasKeeper, err := e.hasReachableLiveKeeper(ctx, item.SHA256, keeperRootCache)
		if err != nil {
			outcome.Error = operationDetail(err)
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		if !hasKeeper && !req.AllowUnverifiedKeeper {
			outcome.Error = "no_live_keeper: no reachable live keeper with matching hash was verified on disk"
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		permit := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			_, err := e.Store.CheckRootWriteAuthority(ctx, item.RootID)
			return err
		}
		if err := root.Source.RemoveRecovered(ctx, item.RecoveryPath, item.RecoveredSignature, item.SHA256, req.Mode, req.RequestID, e.TrashDir, permit); err != nil {
			outcome.Error = operationDetail(err)
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		if err := e.Store.MarkRecoveryPurged(ctx, item.OperationID, item.Ordinal, req.RequestID, req.Mode, time.Now().Unix()); err != nil {
			outcome.Error = operationDetail(err)
			res.FailedCount++
			res.Items = append(res.Items, outcome)
			continue
		}
		outcome.Status = "purged"
		res.PurgedCount++
		res.ReclaimedBytes += item.SizeBytes
		res.Items = append(res.Items, outcome)
	}
	return res, nil
}
