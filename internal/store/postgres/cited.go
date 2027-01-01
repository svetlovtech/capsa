package postgres

import (
	"context"
	"fmt"
)

// What cites a blob of the file store in this database: an asset's row, by its sha256, and a Document's source
// the pass moved to the store — a row of blobs with no bytes in the column. A base in another database cites
// its blobs there: the service asks every database before the file store's Delete.

// CitedHashes is Store.CitedHashes: one statement over the two tables, the hashes a parameter. The answer is
// in the order of the hashes, each once.
func (s *Store) CitedHashes(ctx context.Context, hashes []string) ([]string, error) {
	if len(hashes) == 0 {
		return []string{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT sha256 FROM assets WHERE sha256 = ANY($1::text[])
		UNION SELECT sha256 FROM blobs WHERE content IS NULL AND sha256 = ANY($1::text[]) ORDER BY 1`, hashes)
	if err != nil {
		return nil, fmt.Errorf("cited hashes: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var sum string
		if err := rows.Scan(&sum); err != nil {
			return nil, fmt.Errorf("cited hashes: %w", mapErr(err))
		}
		out = append(out, sum)
	}
	return out, mapErr(rows.Err())
}
