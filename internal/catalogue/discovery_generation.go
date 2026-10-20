package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type DiscoveryGeneration struct {
	Generation       string
	Scope            string
	SeedIDsJSON      string
	PageSnapshotHash string
	PromptVersion    string
	Model            string
}

type DiscoveryCandidate struct {
	Fingerprint        string
	Generation         string
	LeftNoteID         int64
	RightNoteID        int64
	LeftHash           string
	RightHash          string
	PromptVersion      string
	Model              string
	Score              float64
	LexicalSimilarity  float64
	SemanticSimilarity *float64
	Status             string
	DiscoveryID        *int64
}

type DiscoveryCandidateCoverage struct{ Total, Queued, Reviewed, Proposed int }

func (db *DB) GetDiscoveryGeneration(ctx context.Context, generation string) (DiscoveryGeneration, error) {
	var value DiscoveryGeneration
	err := db.conn.QueryRowContext(ctx, `SELECT generation,scope,seed_ids_json,page_snapshot_hash,prompt_version,model FROM discovery_generations WHERE generation=?`, generation).Scan(&value.Generation, &value.Scope, &value.SeedIDsJSON, &value.PageSnapshotHash, &value.PromptVersion, &value.Model)
	return value, err
}

func (db *DB) StageDiscoveryGeneration(ctx context.Context, generation DiscoveryGeneration, candidates []DiscoveryCandidate) error {
	if generation.Generation == "" || len(generation.Generation) > 100 {
		return errors.New("Discovery candidate generation is invalid")
	}
	return db.Immediate(ctx, func(conn *sql.Conn) error {
		_, err := conn.ExecContext(ctx, `INSERT INTO discovery_generations(generation,scope,seed_ids_json,page_snapshot_hash,prompt_version,model) VALUES(?,?,?,?,?,?)`, generation.Generation, generation.Scope, generation.SeedIDsJSON, generation.PageSnapshotHash, generation.PromptVersion, generation.Model)
		if err != nil {
			return err
		}
		for _, candidate := range candidates {
			_, err = conn.ExecContext(ctx, `INSERT INTO discovery_candidates(fingerprint,generation,left_note_id,right_note_id,left_hash,right_hash,prompt_version,model,score,lexical_similarity,semantic_similarity) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(fingerprint) DO UPDATE SET generation=excluded.generation,score=excluded.score,lexical_similarity=excluded.lexical_similarity,semantic_similarity=excluded.semantic_similarity`, candidate.Fingerprint, generation.Generation, candidate.LeftNoteID, candidate.RightNoteID, candidate.LeftHash, candidate.RightHash, candidate.PromptVersion, candidate.Model, candidate.Score, candidate.LexicalSimilarity, candidate.SemanticSimilarity)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (db *DB) DiscoveryCandidates(ctx context.Context, generation, status string, limit int) ([]DiscoveryCandidate, error) {
	if limit < 0 {
		return nil, errors.New("Discovery candidate limit must be a positive integer")
	}
	query := `SELECT fingerprint,generation,left_note_id,right_note_id,left_hash,right_hash,prompt_version,model,score,lexical_similarity,semantic_similarity,status,discovery_id FROM discovery_candidates WHERE generation=?`
	args := []any{generation}
	if status != "" {
		if status != "queued" && status != "reviewed" && status != "proposed" {
			return nil, errors.New("invalid discovery candidate status")
		}
		query += ` AND status=?`
		args = append(args, status)
	}
	query += ` ORDER BY score DESC,fingerprint`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := db.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []DiscoveryCandidate{}
	for rows.Next() {
		var candidate DiscoveryCandidate
		var similarity sql.NullFloat64
		var discoveryID sql.NullInt64
		if err := rows.Scan(&candidate.Fingerprint, &candidate.Generation, &candidate.LeftNoteID, &candidate.RightNoteID, &candidate.LeftHash, &candidate.RightHash, &candidate.PromptVersion, &candidate.Model, &candidate.Score, &candidate.LexicalSimilarity, &similarity, &candidate.Status, &discoveryID); err != nil {
			return nil, err
		}
		if similarity.Valid {
			candidate.SemanticSimilarity = &similarity.Float64
		}
		if discoveryID.Valid {
			candidate.DiscoveryID = &discoveryID.Int64
		}
		result = append(result, candidate)
	}
	return result, rows.Err()
}

func (db *DB) DiscoveryCoverage(ctx context.Context, generation string) (DiscoveryCandidateCoverage, error) {
	var result DiscoveryCandidateCoverage
	err := db.conn.QueryRowContext(ctx, `SELECT COUNT(*),COUNT(*) FILTER (WHERE status='queued'),COUNT(*) FILTER (WHERE status='reviewed'),COUNT(*) FILTER (WHERE status='proposed') FROM discovery_candidates WHERE generation=?`, generation).Scan(&result.Total, &result.Queued, &result.Reviewed, &result.Proposed)
	return result, err
}

type DiscoverySuggestion struct {
	CandidateFingerprint string
	Fingerprint          string
	RelationshipType     string
	Explanation          string
	Significance         string
	PageIDsJSON          string
	PageHashesJSON       string
	SourceIDsJSON        string
	Model                string
	Confidence           float64
}

func (db *DB) ReviewDiscoveryCandidateBatch(ctx context.Context, generation string, candidates []DiscoveryCandidate, suggestions map[string]DiscoverySuggestion) ([]int64, error) {
	inserted := []int64{}
	err := db.Immediate(ctx, func(conn *sql.Conn) error {
		for _, candidate := range candidates {
			suggestion, found := suggestions[candidate.Fingerprint]
			status := "reviewed"
			var discoveryID any = nil
			if found {
				status = "proposed"
				result, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO discoveries(fingerprint,relationship_type,explanation,significance,page_ids_json,page_hashes_json,source_ids_json,production_method,model,confidence) VALUES(?,?,?,?,?,?,?,?,?,?)`, suggestion.Fingerprint, suggestion.RelationshipType, suggestion.Explanation, suggestion.Significance, suggestion.PageIDsJSON, suggestion.PageHashesJSON, suggestion.SourceIDsJSON, "llm_cross_source_review", suggestion.Model, suggestion.Confidence)
				if err != nil {
					return err
				}
				changed, err := result.RowsAffected()
				if err != nil {
					return err
				}
				var id int64
				if err := conn.QueryRowContext(ctx, `SELECT id FROM discoveries WHERE fingerprint=?`, suggestion.Fingerprint).Scan(&id); err != nil {
					return err
				}
				if changed == 1 {
					inserted = append(inserted, id)
				}
				discoveryID = id
			}
			result, err := conn.ExecContext(ctx, `UPDATE discovery_candidates SET status=?,discovery_id=?,reviewed_at=datetime('now') WHERE generation=? AND fingerprint=? AND status='queued'`, status, discoveryID, generation, candidate.Fingerprint)
			if err != nil {
				return err
			}
			changed, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if changed != 1 {
				return fmt.Errorf("Discovery candidate review state changed")
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return inserted, nil
}
