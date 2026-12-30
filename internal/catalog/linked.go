package catalog

import (
	"context"
	"database/sql"
	"fmt"
)

const linkedFiles = `SELECT n.file_id, min(k.file_id) FROM copies n
JOIN files f ON f.id = n.file_id AND f.blake3 IS NULL AND f.state NOT IN ('conflict', 'corrupt')
JOIN copies k ON k.disk_id = n.disk_id AND k.file_key = n.file_key AND k.file_id <> n.file_id AND k.ctime_ns = n.ctime_ns AND k.verified_ns IS NOT NULL
JOIN files g ON g.id = k.file_id AND g.blake3 IS NOT NULL AND g.size = f.size
WHERE n.nlink > 1 AND n.state IN ('ok', 'surplus') AND n.gone_ns IS NULL
GROUP BY n.file_id HAVING count(DISTINCT g.blake3) = 1
ORDER BY n.file_id`

type linkedPair struct{ name, known int64 }

func linkedPairs(ctx context.Context, db *sql.DB) ([]linkedPair, error) {
	rows, err := db.QueryContext(ctx, linkedFiles)
	if err != nil {
		return nil, fmt.Errorf("linked: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var pairs []linkedPair
	for rows.Next() {
		var p linkedPair
		if err := rows.Scan(&p.name, &p.known); err != nil {
			return nil, fmt.Errorf("linked: %w", err)
		}
		pairs = append(pairs, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("linked: %w", err)
	}
	return pairs, nil
}

func TakeLinkedHashes(ctx context.Context, db *sql.DB) (int, error) {
	pairs, err := linkedPairs(ctx, db)
	if err != nil {
		return 0, err
	}
	for _, p := range pairs {
		if err := inTransaction(ctx, db, func(tx *sql.Tx) error {
			for _, q := range []string{
				"UPDATE files SET blake3 = (SELECT blake3 FROM files WHERE id = ?2) WHERE id = ?1",
				"INSERT OR REPLACE INTO file_chunks(file_id, chunks) SELECT ?1, chunks FROM file_chunks WHERE file_id = ?2",
				`UPDATE copies SET verified_ns = k.verified_ns, verify_began_ns = k.verify_began_ns, moved_ctime_ns = NULL FROM copies k JOIN files g ON g.id = k.file_id
WHERE copies.file_id = ?1 AND k.file_id <> ?1 AND k.disk_id = copies.disk_id AND k.file_key = copies.file_key AND k.ctime_ns = copies.ctime_ns
AND k.verified_ns IS NOT NULL AND copies.state IN ('ok', 'surplus') AND g.blake3 = (SELECT blake3 FROM files WHERE id = ?2)`,
			} {
				if _, err := tx.ExecContext(ctx, q, p.name, p.known); err != nil {
					return fmt.Errorf("linked: %w", err)
				}
			}
			return nil
		}); err != nil {
			return 0, err
		}
	}
	return len(pairs), nil
}
