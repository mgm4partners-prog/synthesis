package catalogue

import (
	"context"
	"database/sql"
	"errors"
)

type DiscoveryRecord struct {
	ID               int64
	Fingerprint      string
	Status           string
	RelationshipType string
	Explanation      string
	Significance     string
	PageIDsJSON      string
	PageHashesJSON   string
	SourceIDsJSON    string
	ProductionMethod string
	Model            string
	Confidence       float64
	CreatedAt        string
	ReviewedAt       *string
}

const discoveryColumns = "id, fingerprint, status, relationship_type, explanation, significance, page_ids_json, page_hashes_json, source_ids_json, production_method, model, confidence, created_at, reviewed_at"

func readDiscovery(row interface{ Scan(...any) error }) (DiscoveryRecord, error) {
	var record DiscoveryRecord
	var reviewed sql.NullString
	if err := row.Scan(&record.ID, &record.Fingerprint, &record.Status, &record.RelationshipType, &record.Explanation, &record.Significance, &record.PageIDsJSON, &record.PageHashesJSON, &record.SourceIDsJSON, &record.ProductionMethod, &record.Model, &record.Confidence, &record.CreatedAt, &reviewed); err != nil {
		return DiscoveryRecord{}, err
	}
	record.ReviewedAt = nullable(reviewed)
	return record, nil
}

func (db *DB) GetDiscovery(ctx context.Context, id int64) (DiscoveryRecord, error) {
	if id < 1 {
		return DiscoveryRecord{}, sql.ErrNoRows
	}
	return readDiscovery(db.conn.QueryRowContext(ctx, "SELECT "+discoveryColumns+" FROM discoveries WHERE id=?", id))
}

func (db *DB) ListDiscoveries(ctx context.Context, status string) ([]DiscoveryRecord, error) {
	query := "SELECT " + discoveryColumns + " FROM discoveries"
	var args []any
	if status != "" {
		if status != "pending" && status != "investigating" && status != "confirmed" && status != "rejected" {
			return nil, errors.New("invalid discovery status")
		}
		query += " WHERE status=?"
		args = append(args, status)
	}
	rows, err := db.conn.QueryContext(ctx, query+" ORDER BY created_at DESC,id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []DiscoveryRecord{}
	for rows.Next() {
		record, err := readDiscovery(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, rows.Err()
}

func (db *DB) ReviewDiscovery(ctx context.Context, id int64, status string) (bool, error) {
	if id < 1 {
		return false, nil
	}
	condition := "status IN ('pending','investigating')"
	if status == "investigating" {
		condition = "status='pending'"
	} else if status != "confirmed" && status != "rejected" {
		return false, errors.New("invalid discovery review status")
	}
	result, err := db.conn.ExecContext(ctx, `UPDATE discoveries SET status=?, reviewed_at=datetime('now') WHERE id=? AND `+condition, status, id)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}
