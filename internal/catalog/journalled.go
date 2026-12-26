package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type journalled struct {
	replaced, unlinked, left, keys map[string]bool
	folders                        []string
}

func readJournalled(ctx context.Context, tx *sql.Tx) (*journalled, error) {
	rows, err := tx.QueryContext(ctx, `SELECT kind, lpath, COALESCE(lpath2, x''), COALESCE(file_key, ''), folder FROM view_ops
		WHERE taken_ns IS NULL AND state = 'done' AND kind IN ('replace', 'rename', 'unlink')`)
	if err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	j := &journalled{replaced: map[string]bool{}, unlinked: map[string]bool{}, left: map[string]bool{}, keys: map[string]bool{}}
	for rows.Next() {
		var kind, key string
		var from, to []byte
		var folder bool
		if err := rows.Scan(&kind, &from, &to, &key, &folder); err != nil {
			return nil, fmt.Errorf("view journal: %w", err)
		}
		switch {
		case kind == "unlink":
			j.unlinked[string(from)] = true
		case folder:
			j.folders = append(j.folders, string(from)+"/")
		default:
			j.left[string(from)] = true
			if kind == "replace" {
				j.replaced[string(to)], j.keys[key] = true, true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	return j, nil
}

func (j *journalled) movedAway(path string) bool {
	if j.left[path] {
		return true
	}
	for _, folder := range j.folders {
		if strings.HasPrefix(path, folder) {
			return true
		}
	}
	return false
}
