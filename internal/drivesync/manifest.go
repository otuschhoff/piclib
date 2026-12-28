package drivesync

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/driveprovider"
)

const MaxManifestGenerations = 200
const MaxRemoteObjects = 100000
const MaxManifestBytes = 64 << 20

type manifestNode struct {
	file     driveprovider.File
	manifest *Manifest
	hash     string
	compact  bool
}
type manifestLog struct {
	tip        *manifestNode
	historical map[string]bool
	manifests  map[string]bool
}

func manifestName(generation int64, plan string) string {
	return fmt.Sprintf(".piclib-sync.%020d.%s.json", generation, plan)
}
func isManifest(name string) bool {
	return name == ".piclib-sync.json" || strings.HasPrefix(name, ".piclib-sync.") && strings.HasSuffix(name, ".json")
}

// Immutable generations cannot erase a competing writer. A complete inventory
// must prove one connected hash-linked chain; forks never select a "latest" win.
func readManifestLog(ctx context.Context, p Provider, files []driveprovider.File, namespace, selection string, cache map[string]*manifestNode) (manifestLog, error) {
	out := manifestLog{historical: map[string]bool{}, manifests: map[string]bool{}}
	nodes := map[string]*manifestNode{}
	if len(files) > MaxRemoteObjects {
		return out, ErrUnsupported
	}
	for _, file := range files {
		if !isManifest(file.Name) {
			continue
		}
		if len(nodes) >= MaxManifestGenerations || file.Trashed || !file.OwnedByMe || file.DriveID != "" {
			return out, ErrReview
		}
		node := cache[file.ID]
		if node != nil {
			// A possibly stale list response is not a cache-validity proof.
			// Recheck actual metadata even for historical immutable bodies.
			current, err := p.Get(ctx, file.ID)
			if err != nil {
				return out, err
			}
			if !sameManifestLocation(current, file) {
				return out, ErrReview
			}
			file = current
		}
		if node == nil || !sameRemote(node.file, file) {
			data, verified, err := readManifestSnapshot(ctx, p, file)
			if err != nil {
				return out, err
			}
			file = verified
			m, err := decodeManifest(data, namespace, selection)
			if err != nil {
				return out, err
			}
			if m.Version == 2 {
				plan := strings.TrimSuffix(strings.TrimPrefix(file.Name, fmt.Sprintf(".piclib-sync.%020d.", m.Generation)), ".json")
				id, err := uuid.Parse(plan)
				if err != nil || id.String() != plan || file.Name != manifestName(m.Generation, plan) {
					return out, ErrReview
				}
			}
			if m.Version == 1 && file.Name != ".piclib-sync.json" {
				return out, ErrReview
			}
			node = &manifestNode{file: file, manifest: m, hash: hash(data)}
			cache[file.ID] = node
		}
		nodes[file.ID] = node
		out.manifests[file.ID] = true
		for _, item := range node.manifest.Items {
			out.historical[item.RemoteID] = true
		}
	}
	if len(nodes) == 0 {
		return out, nil
	}
	children := map[string]string{}
	var root *manifestNode
	for id, node := range nodes {
		m := node.manifest
		if m.ParentID == "" {
			if root != nil {
				return out, ErrReview
			}
			root = node
		} else {
			parent := nodes[m.ParentID]
			if parent == nil || parent.hash != m.ParentHash || m.Generation != parent.manifest.Generation+1 || children[m.ParentID] != "" {
				return out, ErrReview
			}
			children[m.ParentID] = id
		}
	}
	if root == nil {
		return out, ErrReview
	}
	visited := 0
	tip := root
	for {
		visited++
		next := children[tip.file.ID]
		if next == "" {
			break
		}
		if visited > len(nodes) {
			return out, ErrReview
		}
		tip = nodes[next]
	}
	if visited != len(nodes) {
		return out, ErrReview
	}
	if tip.compact {
		data, verified, err := readManifestSnapshot(ctx, p, tip.file)
		if err != nil {
			return out, err
		}
		if hash(data) != tip.hash {
			return out, ErrReview
		}
		tip.file = verified
		m, err := decodeManifest(data, namespace, selection)
		if err != nil {
			return out, err
		}
		tip.manifest = m
		tip.compact = false
	}
	// Historical annotation bodies are unnecessary for chain validation. Keep
	// only their bounded identity/path/hash descriptors in the in-run cache.
	for id, node := range nodes {
		if id == tip.file.ID {
			continue
		}
		for i := range node.manifest.Items {
			node.manifest.Items[i].Metadata = Metadata{}
		}
		node.compact = true
	}
	out.tip = tip
	return out, nil
}
