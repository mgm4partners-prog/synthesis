package catalogue

import (
	"context"
	"database/sql"
	"errors"
)

type ProposalRecord struct {
	ID             int64
	SourceID       int64
	Status         string
	ProposalJSON   string
	DraftJSON      *string
	DraftUpdatedAt *string
	CreatedAt      string
	ReviewedAt     *string
}

const proposalColumns = "id, source_id, status, proposal_json, draft_json, draft_updated_at, created_at, reviewed_at"

func readProposal(row interface{ Scan(...any) error }) (ProposalRecord, error) {
	var record ProposalRecord
	var draft, draftUpdatedAt, reviewedAt sql.NullString
	if err := row.Scan(&record.ID, &record.SourceID, &record.Status, &record.ProposalJSON, &draft, &draftUpdatedAt, &record.CreatedAt, &reviewedAt); err != nil {
		return ProposalRecord{}, err
	}
	record.DraftJSON = nullable(draft)
	record.DraftUpdatedAt = nullable(draftUpdatedAt)
	record.ReviewedAt = nullable(reviewedAt)
	return record, nil
}

func (db *DB) AddProposal(ctx context.Context, sourceID int64, proposalJSON string) (int64, error) {
	if sourceID < 1 {
		return 0, errors.New("invalid proposal source ID")
	}
	result, err := db.conn.ExecContext(ctx, "INSERT INTO ingest_proposals(source_id, proposal_json) VALUES(?, ?)", sourceID, proposalJSON)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func (db *DB) GetProposal(ctx context.Context, id int64) (ProposalRecord, error) {
	if id < 1 {
		return ProposalRecord{}, sql.ErrNoRows
	}
	return readProposal(db.conn.QueryRowContext(ctx, "SELECT "+proposalColumns+" FROM ingest_proposals WHERE id = ?", id))
}

func (db *DB) GetProposalForSource(ctx context.Context, sourceID int64) (ProposalRecord, error) {
	if sourceID < 1 {
		return ProposalRecord{}, sql.ErrNoRows
	}
	return readProposal(db.conn.QueryRowContext(ctx, "SELECT "+proposalColumns+" FROM ingest_proposals WHERE source_id = ?", sourceID))
}

func (db *DB) ListProposals(ctx context.Context, status string) ([]ProposalRecord, error) {
	query := "SELECT " + proposalColumns + " FROM ingest_proposals"
	var args []any
	if status != "" {
		if status != "pending" && status != "approved" && status != "rejected" {
			return nil, errors.New("invalid proposal status")
		}
		query += " WHERE status = ?"
		args = append(args, status)
	}
	rows, err := db.conn.QueryContext(ctx, query+" ORDER BY created_at DESC, id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ProposalRecord{}
	for rows.Next() {
		record, err := readProposal(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, rows.Err()
}

func (db *DB) ReplacePendingProposal(ctx context.Context, id int64, proposalJSON string) (bool, error) {
	if id < 1 {
		return false, nil
	}
	result, err := db.conn.ExecContext(ctx, `UPDATE ingest_proposals SET proposal_json = ?, created_at = datetime('now'), reviewed_at = NULL, draft_json = NULL, draft_updated_at = NULL WHERE id = ? AND status = 'pending'`, proposalJSON, id)
	if err != nil {
		return false, err
	}
	changes, err := result.RowsAffected()
	return changes == 1, err
}

func (db *DB) SavePendingProposalDraft(ctx context.Context, id int64, draftJSON string) (bool, error) {
	if id < 1 {
		return false, nil
	}
	result, err := db.conn.ExecContext(ctx, `UPDATE ingest_proposals SET draft_json = ?, draft_updated_at = datetime('now') WHERE id = ? AND status = 'pending'`, draftJSON, id)
	if err != nil {
		return false, err
	}
	changes, err := result.RowsAffected()
	return changes == 1, err
}

func (db *DB) ReviewProposal(ctx context.Context, id int64, status string) (bool, error) {
	if status != "approved" && status != "rejected" {
		return false, errors.New("invalid review status")
	}
	if id < 1 {
		return false, nil
	}
	result, err := db.conn.ExecContext(ctx, `UPDATE ingest_proposals SET status = ?, reviewed_at = datetime('now'), draft_json = NULL, draft_updated_at = NULL WHERE id = ? AND status = 'pending'`, status, id)
	if err != nil {
		return false, err
	}
	changes, err := result.RowsAffected()
	return changes == 1, err
}
