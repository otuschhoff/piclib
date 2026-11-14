package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
)

// A saturated retrieval graph must fail atomically, never publish partial
// candidate counts or create an unbounded all-pairs Settings task.
const statisticsSimilarityBudget = 1_000_000

func statisticsSimilarity(ctx context.Context, tx *sql.Tx, files []statisticsFile, budget int) error {
	positions := make(map[ID]int, len(files))
	for i := range files {
		positions[files[i].FileID] = i
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+similarityRecordColumns+similarityRecordJoin+
		" WHERE "+similarityLive+" AND "+similarityFresh+" ORDER BY f.id", SimilarityRecipe)
	if err != nil {
		return err
	}
	var records []similarityRecord
	index := map[ID]int{}
	for rows.Next() {
		record, e := scanSimilarityRecord(rows)
		if e != nil {
			err = e
			break
		}
		position, ok := positions[record.file.ID]
		if !ok || files[position].Hash == "" {
			continue
		}
		index[record.file.ID] = len(records)
		records = append(records, record)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil || len(records) < 2 {
		return err
	}
	type pair struct{ a, b ID }
	rejected := map[pair]bool{}
	rows, err = tx.QueryContext(ctx, "SELECT file_a,file_b,revision_a,revision_b FROM similarity_reviews WHERE recipe=? AND decision='rejected'", SimilarityRecipe)
	if err != nil {
		return err
	}
	for rows.Next() {
		var a, b ID
		var ra, rb string
		if err = rows.Scan(&a, &b, &ra, &rb); err != nil {
			break
		}
		ai, aok := index[a]
		bi, bok := index[b]
		if aok && bok && records[ai].revision == ra && records[bi].revision == rb {
			rejected[pair{a, b}] = true
		}
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	// Group by verified payload hash so even a saturated exact-duplicate band
	// never expands its same-blob instances into a quadratic candidate graph.
	buckets := map[int]map[string][]int{}
	rows, err = tx.QueryContext(ctx, "SELECT file_id,band,value FROM similarity_bands WHERE recipe=? ORDER BY file_id,band", SimilarityRecipe)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id ID
		var band, value int
		if err = rows.Scan(&id, &band, &value); err != nil {
			break
		}
		i, ok := index[id]
		if !ok || band < 0 || band > 7 || records[i].pixels.Bands()[band] != byte(value) {
			continue
		}
		key := band*256 + value
		if buckets[key] == nil {
			buckets[key] = map[string][]int{}
		}
		hash := records[i].file.SHA256
		buckets[key][hash] = append(buckets[key][hash], i)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	hashes := map[int][]string{}
	for key, groups := range buckets {
		for hash := range groups {
			hashes[key] = append(hashes[key], hash)
		}
		sort.Strings(hashes[key])
	}
	examined := 0
	for ai, a := range records {
		seen := map[int]bool{}
		for band, value := range a.pixels.Bands() {
			key := band*256 + int(value)
			for _, hash := range hashes[key] {
				if hash == a.file.SHA256 {
					continue
				}
				for _, bi := range buckets[key][hash] {
					if err := ctx.Err(); err != nil {
						return err
					}
					if bi == ai || seen[bi] {
						continue
					}
					seen[bi] = true
					examined++
					if examined > budget {
						return fmt.Errorf("%w: similarity candidate retrieval exceeds bounded statistics budget", ErrInvariant)
					}
					b := records[bi]
					key := pair{a.file.ID, b.file.ID}
					if ai > bi {
						key = pair{b.file.ID, a.file.ID}
					}
					if rejected[key] {
						continue
					}
					match, _ := classifySimilarity(a, b)
					if match.Kind == "different" {
						continue
					}
					ap, bp := positions[a.file.ID], positions[b.file.ID]
					files[ap].categories |= statisticsCategoryBit("similar_candidates")
					files[bp].categories |= statisticsCategoryBit("similar_candidates")
					if match.Kind != "resized_recompressed" {
						continue
					}
					areaA, err := statisticsPixelArea(a.file.Extraction.Width, a.file.Extraction.Height)
					if err != nil {
						return err
					}
					areaB, err := statisticsPixelArea(b.file.Extraction.Width, b.file.Extraction.Height)
					if err != nil {
						return err
					}
					if areaA < areaB {
						files[ap].categories |= statisticsCategoryBit("low_resolution_candidates")
					} else if areaB < areaA {
						files[bp].categories |= statisticsCategoryBit("low_resolution_candidates")
					}
				}
			}
		}
	}
	return nil
}

func statisticsPixelArea(width, height int) (int64, error) {
	if width <= 0 || height <= 0 || int64(width) > math.MaxInt64/int64(height) {
		return 0, ErrInvariant
	}
	return int64(width) * int64(height), nil
}
