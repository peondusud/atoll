package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"math"
)

// newestSeenSQL reads the newest time the catalog saw through the index of the events' times: the latest time of its
// events, each the clock as a run of Atoll read it, and NULL with no event (specs.md §15.6).
const newestSeenSQL = "SELECT MAX(ts_ns) FROM events"

// rowQuerier is what reads one row: a catalog, or a transaction of it.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func newestSeen(ctx context.Context, q rowQuerier) (sql.NullInt64, error) {
	var newest sql.NullInt64
	if err := q.QueryRowContext(ctx, newestSeenSQL).Scan(&newest); err != nil {
		return newest, fmt.Errorf("the newest time: %w", err)
	}
	return newest, nil
}

// ClockBehind says whether the clock guard stands at nowNS, the wall clock earlier than the newest time the catalog
// saw, and gives that time (specs.md §15.6). A catalog with no event has seen none, and no clock is behind it.
func ClockBehind(ctx context.Context, db *sql.DB, nowNS int64) (newestNS int64, behind bool, err error) {
	newest, err := newestSeen(ctx, db)
	if err != nil {
		return 0, false, err
	}
	return newest.Int64, newest.Valid && nowNS < newest.Int64, nil
}

// dated gives the time an entry of the trash carries, and when its retention ends: the clock's, or, while the clock is
// behind the newest time the catalog saw, that time, with a retention as long (specs.md §15.6, §17.1). A retention
// counted from a clock that is behind would be over, or nearly, once the clock is right.
func dated(ctx context.Context, tx *sql.Tx, nowNS, expiresNS int64) (dateNS, endNS int64, err error) {
	newest, err := newestSeen(ctx, tx)
	if err != nil {
		return 0, 0, err
	}
	if !newest.Valid || nowNS >= newest.Int64 {
		return nowNS, expiresNS, nil
	}
	// The retention as it was asked, at the largest time the catalog holds if that is past it (specs.md §9).
	later := newest.Int64 - nowNS
	if expiresNS > math.MaxInt64-later {
		return newest.Int64, math.MaxInt64, nil
	}
	return newest.Int64, expiresNS + later, nil
}
