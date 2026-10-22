package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"strings"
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

type DiscoverySearch struct {
	Status           string
	Text             string
	RelationshipType string
	Limit            int
	Offset           int
}

func discoveryStatusCondition(status string) (string, []any, error) {
	switch status {
	case "open":
		return "d.status IN ('pending','investigating')", nil, nil
	case "all":
		return "", nil, nil
	case "pending", "investigating", "confirmed", "rejected":
		return "d.status=?", []any{status}, nil
	default:
		return "", nil, errors.New("invalid discovery status")
	}
}

func (db *DB) DiscoveryTitleIndex(ctx context.Context) (map[int64]string, map[int64]string, error) {
	load := func(table string) (map[int64]string, error) {
		rows, err := db.conn.QueryContext(ctx, "SELECT id,title FROM "+table)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		titles := map[int64]string{}
		for rows.Next() {
			var id int64
			var title string
			if err := rows.Scan(&id, &title); err != nil {
				return nil, err
			}
			titles[id] = title
		}
		return titles, rows.Err()
	}
	notes, err := load("notes")
	if err != nil {
		return nil, nil, err
	}
	sources, err := load("sources")
	return notes, sources, err
}

func (db *DB) discoveryTypes(ctx context.Context, condition string, args []any) ([]string, error) {
	query := "SELECT DISTINCT d.relationship_type FROM discoveries AS d"
	if condition != "" {
		query += " WHERE " + condition
	}
	rows, err := db.conn.QueryContext(ctx, query+" ORDER BY d.relationship_type", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	types := []string{}
	for rows.Next() {
		var relationshipType string
		if err := rows.Scan(&relationshipType); err != nil {
			return nil, err
		}
		types = append(types, relationshipType)
	}
	return types, rows.Err()
}

// FilterDiscoveries scans in stable order and retains only the requested page.
// The callback uses title maps prepared once by the caller, avoiding a query
// or full view construction for every discovery being tested.
func (db *DB) FilterDiscoveries(ctx context.Context, search DiscoverySearch, matches func(DiscoveryRecord) (bool, error)) ([]DiscoveryRecord, int, []string, error) {
	if search.Limit < 1 || search.Limit > 100 || search.Offset < 0 || search.Offset > 100_000 {
		return nil, 0, nil, errors.New("invalid discovery page")
	}
	condition, statusArgs, err := discoveryStatusCondition(search.Status)
	if err != nil {
		return nil, 0, nil, err
	}
	types, err := db.discoveryTypes(ctx, condition, statusArgs)
	if err != nil {
		return nil, 0, nil, err
	}
	args := append([]any{}, statusArgs...)
	if search.RelationshipType != "" {
		if condition != "" {
			condition += " AND "
		}
		condition += "d.relationship_type=?"
		args = append(args, search.RelationshipType)
	}
	query := "SELECT " + discoveryColumns + " FROM discoveries AS d"
	if condition != "" {
		query += " WHERE " + condition
	}
	rows, err := db.conn.QueryContext(ctx, query+" ORDER BY d.created_at DESC,d.id DESC", args...)
	if err != nil {
		return nil, 0, nil, err
	}
	defer rows.Close()
	result := []DiscoveryRecord{}
	total := 0
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, 0, nil, err
		}
		record, err := readDiscovery(rows)
		if err != nil {
			return nil, 0, nil, err
		}
		match, err := matches(record)
		if err != nil {
			return nil, 0, nil, err
		}
		if match {
			if total >= search.Offset && len(result) < search.Limit {
				result = append(result, record)
			}
			total++
		}
	}
	return result, total, types, rows.Err()
}

// SearchDiscoveries applies the list filter before pagination, so a page's total
// and order do not depend on how many records the caller has already loaded.
func (db *DB) SearchDiscoveries(ctx context.Context, search DiscoverySearch) ([]DiscoveryRecord, int, []string, error) {
	if search.Limit < 1 || search.Limit > 100 || search.Offset < 0 || search.Offset > 100_000 {
		return nil, 0, nil, errors.New("invalid discovery page")
	}
	statusCondition, args, err := discoveryStatusCondition(search.Status)
	if err != nil {
		return nil, 0, nil, err
	}
	where := []string{}
	if statusCondition != "" {
		where = append(where, statusCondition)
	}
	typeArgs := append([]any{}, args...)
	if search.RelationshipType != "" {
		where = append(where, "d.relationship_type=?")
		args = append(args, search.RelationshipType)
	}
	condition := ""
	if len(where) != 0 {
		condition = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := db.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM discoveries AS d"+condition, args...).Scan(&total); err != nil {
		return nil, 0, nil, err
	}
	queryArgs := append(append([]any{}, args...), search.Limit, search.Offset)
	rows, err := db.conn.QueryContext(ctx, "SELECT "+discoveryColumns+" FROM discoveries AS d"+condition+" ORDER BY d.created_at DESC,d.id DESC LIMIT ? OFFSET ?", queryArgs...)
	if err != nil {
		return nil, 0, nil, err
	}
	defer rows.Close()
	records := []DiscoveryRecord{}
	for rows.Next() {
		record, err := readDiscovery(rows)
		if err != nil {
			return nil, 0, nil, err
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, nil, err
	}
	// Type choices cover the whole status queue, even when the current text or
	// type filter hides every item of a particular relationship type.
	types, err := db.discoveryTypes(ctx, statusCondition, typeArgs)
	return records, total, types, err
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
