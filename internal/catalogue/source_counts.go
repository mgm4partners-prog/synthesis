package catalogue

import "context"

// SourcePageCounts counts provenance in SQLite without loading every linked page.
// A page supported by several sources contributes once to each source's count.
func (db *DB) SourcePageCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := db.conn.QueryContext(ctx, `SELECT ns.source_id, count(*)
		FROM note_sources ns JOIN notes n ON n.id = ns.note_id
		GROUP BY ns.source_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[int64]int)
	for rows.Next() {
		var id int64
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		counts[id] = count
	}
	return counts, rows.Err()
}
