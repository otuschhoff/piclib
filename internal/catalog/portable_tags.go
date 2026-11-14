package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

func exportPortableTags(ctx context.Context, tx *sql.Tx, g *PortableGraph) error {
	wanted := map[ID]bool{}
	selected := map[ID]bool{}
	for _, id := range g.Options.Photos {
		selected[id] = true
	}
	for _, m := range g.Metadata {
		if m.Field != "tags" {
			continue
		}
		labels, err := tagStrings(m.Value)
		if err != nil {
			continue
		}
		for _, label := range labels {
			_, key, err := NormalizeTag(label)
			if err != nil {
				return err
			}
			var id ID
			if err := tx.QueryRowContext(ctx, "SELECT tag_id FROM tag_aliases WHERE normalized=?", key).Scan(&id); err != nil {
				return err
			}
			wanted[id] = true
		}
	}
	if g.Options.IncludeHistory {
		partialHistory := false
		rows, err := tx.QueryContext(ctx, "SELECT id,tag_id,action,actor,created_at,restored,outcomes,before_json,after_json FROM tag_history ORDER BY id")
		if err != nil {
			return err
		}
		for rows.Next() {
			var h PortableTagHistory
			var outcomes, before, after string
			if err := rows.Scan(&h.ID, &h.TagID, &h.Action, &h.Actor, &h.CreatedAt, &h.Restored, &outcomes, &before, &after); err != nil {
				return errors.Join(err, rows.Close())
			}
			if len(before)+len(after)+len(outcomes) > PortableMaxBytes {
				return errors.Join(portableError("tag history byte budget"), rows.Close())
			}
			if err := json.Unmarshal([]byte(before), &h.Before); err != nil {
				return errors.Join(err, rows.Close())
			}
			if err := json.Unmarshal([]byte(after), &h.After); err != nil {
				return errors.Join(err, rows.Close())
			}
			if err := json.Unmarshal([]byte(outcomes), &h.Outcomes); err != nil {
				return errors.Join(err, rows.Close())
			}
			include := len(h.Before.Photos)+len(h.After.Photos) > 0
			hasSelected := false
			for _, snapshot := range []tagSnapshot{h.Before, h.After} {
				for _, p := range snapshot.Photos {
					hasSelected = hasSelected || selected[p.Photo]
					if !selected[p.Photo] {
						include = false
					}
					for _, outcome := range h.Outcomes {
						if !selected[outcome.Photo] {
							include = false
						}
					}
				}
			}
			if !include {
				partialHistory = partialHistory || hasSelected
				continue
			}
			wanted[h.TagID] = true
			for _, snapshot := range []tagSnapshot{h.Before, h.After} {
				for _, t := range snapshot.Tags {
					wanted[t.ID] = true
				}
				for _, alias := range snapshot.Aliases {
					wanted[alias.Tag] = true
				}
			}
			if !strings.HasPrefix(h.Actor, "portable:actor:") {
				h.Actor = "portable:actor:" + portableDigest(h.Actor)
			}
			// Global counts are not recovery fences and would disclose external
			// membership even when the complete affected photo scope is selected.
			for i := range h.Before.Tags {
				h.Before.Tags[i].Assigned = 0
			}
			for i := range h.After.Tags {
				h.After.Tags[i].Assigned = 0
			}
			g.TagHistory = append(g.TagHistory, h)
			if len(g.TagHistory) > PortableMaxNodes {
				return errors.Join(portableError("tag history node budget"), rows.Close())
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if partialHistory {
			g.Omissions = append(g.Omissions, "tag recovery events spanning unselected photos; no partial recovery journal exported")
		}
	}
	// A merged source has its own published identity and recoverable name.
	ids := []ID{}
	for id := range wanted {
		ids = append(ids, id)
	}
	for i := 0; i < len(ids); i++ {
		t, err := tagAt(ctx, tx, ids[i])
		if err != nil {
			return err
		}
		if t.MergedInto != "" && !wanted[ID(t.MergedInto)] {
			wanted[ID(t.MergedInto)] = true
			ids = append(ids, ID(t.MergedInto))
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		t, err := tagAt(ctx, tx, id)
		if err != nil {
			return err
		}
		// Membership counts are recomputed from the selected graph on restore.
		t.Assigned = 0
		g.Tags = append(g.Tags, t)
		rows, err := tx.QueryContext(ctx, "SELECT normalized,tag_id FROM tag_aliases WHERE tag_id=? ORDER BY normalized", id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var alias tagAlias
			if err := rows.Scan(&alias.Normalized, &alias.Tag); err != nil {
				return errors.Join(err, rows.Close())
			}
			g.TagAliases = append(g.TagAliases, alias)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if len(g.Tags)+len(g.TagAliases)+len(g.TagHistory) > PortableMaxNodes {
			return portableError("tag node budget")
		}
	}
	return nil
}

func validatePortableTags(g *PortableGraph, metadata map[int64]bool, selected map[ID]bool) error {
	tags := map[ID]Tag{}
	tagMetadata := map[int64]PortableMetadata{}
	for _, value := range g.Metadata {
		tagMetadata[value.ID] = value
	}
	active := map[string]bool{}
	for _, t := range g.Tags {
		display, key, err := NormalizeTag(t.Label)
		if err != nil || display != t.Label || key != t.Normalized || t.Revision < 1 || !portableCounter(t.ID, g.Counters.Tags) || tags[t.ID].ID != "" {
			return portableError("tag identity")
		}
		if !t.Deleted && active[key] {
			return portableError("tag collision")
		}
		if !t.Deleted {
			active[key] = true
		}
		tags[t.ID] = t
	}
	for _, t := range g.Tags {
		if t.MergedInto != "" && (tags[ID(t.MergedInto)].ID == "" || !t.Deleted || t.MergedInto == string(t.ID)) {
			return portableError("tag merge identity")
		}
	}
	aliases := map[string]bool{}
	for _, alias := range g.TagAliases {
		_, key, err := NormalizeTag(alias.Normalized)
		if err != nil || key != alias.Normalized || aliases[key] || tags[alias.Tag].ID == "" {
			return portableError("tag alias")
		}
		aliases[key] = true
	}
	for _, m := range g.Metadata {
		if m.Field != "tags" || string(m.Value) == "null" {
			continue
		}
		labels, err := tagStrings(m.Value)
		if err != nil {
			return err
		}
		for _, label := range labels {
			_, key, err := NormalizeTag(label)
			if err != nil || !aliases[key] {
				return portableError("tag metadata identity")
			}
		}
	}
	history := map[ID]bool{}
	for _, h := range g.TagHistory {
		if history[h.ID] || !portableCounter(h.ID, g.Counters.TagHistory) || tags[h.TagID].ID == "" || !strings.HasPrefix(h.Actor, "portable:actor:") || !canonicalHash(strings.TrimPrefix(h.Actor, "portable:actor:")) || !text(h.CreatedAt, 64) {
			return portableError("tag history identity")
		}
		history[h.ID] = true
		if !slices.Contains([]string{"add", "remove", "replace", "reset", "rename", "merge", "delete", "restore", "create"}, h.Action) {
			return portableError("tag history action")
		}
		for _, snapshot := range []tagSnapshot{h.Before, h.After} {
			seen := map[ID]bool{}
			for _, t := range snapshot.Tags {
				if tags[t.ID].ID == "" || seen[t.ID] || t.Revision < 1 {
					return portableError("tag history reference")
				}
				seen[t.ID] = true
				_, key, err := NormalizeTag(t.Label)
				if err != nil || key != t.Normalized {
					return portableError("tag history label")
				}
			}
			seenAliases := map[string]bool{}
			for _, alias := range snapshot.Aliases {
				_, key, err := NormalizeTag(alias.Normalized)
				if err != nil || key != alias.Normalized || tags[alias.Tag].ID == "" || seenAliases[key] {
					return portableError("tag history alias")
				}
				seenAliases[key] = true
			}
			seenPhotos := map[ID]bool{}
			for _, p := range snapshot.Photos {
				if !selected[p.Photo] || p.Revision < 1 || seenPhotos[p.Photo] {
					return portableError("tag history photo")
				}
				seenPhotos[p.Photo] = true
				seenMetadata := map[int64]bool{}
				for _, id := range p.Accepted {
					if !metadata[id] || seenMetadata[id] {
						return portableError("tag history metadata")
					}
					value := tagMetadata[id]
					if value.Subject.Photo != p.Photo || value.Subject.Version != nil || value.Subject.Representation != nil ||
						value.Field != "tags" || value.SourceKind != "user" || value.SourceRef != overrideRef {
						return portableError("tag history metadata authority")
					}
					seenMetadata[id] = true
				}
			}
		}
		for _, o := range h.Outcomes {
			if !selected[o.Photo] || !slices.Contains([]string{"applied", "unchanged", "conflict", "not_found"}, o.Status) {
				return portableError("tag history outcome")
			}
		}
	}
	return nil
}
