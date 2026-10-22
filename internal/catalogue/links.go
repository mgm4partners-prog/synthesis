package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"sort"
)

func (db *DB) sourceIDsByNote(ctx context.Context) (map[int64]map[int64]bool, error) {
	rows, err := db.conn.QueryContext(ctx, "SELECT note_id, source_id FROM note_sources ORDER BY note_id, source_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[int64]map[int64]bool{}
	for rows.Next() {
		var noteID, sourceID int64
		if err := rows.Scan(&noteID, &sourceID); err != nil {
			return nil, err
		}
		if result[noteID] == nil {
			result[noteID] = map[int64]bool{}
		}
		result[noteID][sourceID] = true
	}
	return result, rows.Err()
}

func sharedSource(left, right map[int64]bool) bool {
	if len(left) == 0 {
		return false
	}
	for id := range left {
		if right[id] {
			return true
		}
	}
	return false
}

// ComputeLinks replaces the complete derived graph with positive, reciprocal,
// cross-source nearest-neighbour suggestions. Callers serialize it with page
// mutation jobs so the rankings are computed from one stable index.
func (db *DB) ComputeLinks(ctx context.Context, k int) (int, error) {
	if k < 1 || k > 100 {
		return 0, errors.New("semantic neighbour count must be 1-100")
	}
	notes, err := db.ListNotes(ctx)
	if err != nil {
		return 0, err
	}
	sources, err := db.sourceIDsByNote(ctx)
	if err != nil {
		return 0, err
	}
	var pool int
	if err := db.conn.QueryRowContext(ctx, "SELECT count(*) FROM embeddings").Scan(&pool); err != nil {
		return 0, err
	}
	rankings := map[int64]map[int64]float64{}
	for _, note := range notes {
		values, err := db.Embedding(ctx, note.ID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		chosen := map[int64]float64{}
		limit := k*4 + 1 // Leave room for the page itself and same-source neighbours.
		if limit < 32 {
			limit = 32
		}
		if limit > pool {
			limit = pool
		}
		for limit > 0 {
			nearest, err := db.FindNearest(ctx, note.ID, values, limit)
			if err != nil {
				return 0, err
			}
			for _, neighbour := range nearest {
				if sharedSource(sources[note.ID], sources[neighbour.ID]) || neighbour.Similarity <= 0 || math.IsNaN(neighbour.Similarity) || math.IsInf(neighbour.Similarity, 0) {
					continue
				}
				chosen[neighbour.ID] = neighbour.Similarity
				if len(chosen) >= k {
					break
				}
			}
			if len(chosen) >= k || limit == pool {
				break
			}
			limit *= 2
			if limit > pool {
				limit = pool
			}
		}
		rankings[note.ID] = chosen
	}
	type pair struct {
		left, right int64
		similarity  float64
	}
	pairs := []pair{}
	for noteID, chosen := range rankings {
		for neighbourID, score := range chosen {
			if noteID >= neighbourID {
				continue
			}
			reciprocal, found := rankings[neighbourID][noteID]
			if !found {
				continue
			}
			if reciprocal < score {
				score = reciprocal
			}
			pairs = append(pairs, pair{noteID, neighbourID, score})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].left != pairs[j].left {
			return pairs[i].left < pairs[j].left
		}
		return pairs[i].right < pairs[j].right
	})
	err = db.Immediate(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, "DELETE FROM links"); err != nil {
			return err
		}
		for _, pair := range pairs {
			if _, err := conn.ExecContext(ctx, `INSERT INTO links(source_note_id,target_note_id,similarity) VALUES(?,?,?)`, pair.left, pair.right, pair.similarity); err != nil {
				return err
			}
		}
		return nil
	})
	return len(pairs), err
}
