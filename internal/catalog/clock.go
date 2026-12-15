package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"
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
// behind the newest time the catalog saw, that time, and the largest time the catalog holds, so that it goes for no
// age until the first purge that finds the clock right gives it its retention from then (RestartHeld; specs.md §15.6,
// §17.1). A retention counted from a clock that is behind would be over, or nearly, once the clock is right; and one
// counted from that newest time, which may be long before the move, as when the machine was off, was over at once
// (flaw 92 of conformance/models/README.md, the maintainer's remedy (a), 2026-12-15).
func dated(ctx context.Context, tx *sql.Tx, nowNS, expiresNS int64) (dateNS, endNS int64, err error) {
	newest, err := newestSeen(ctx, tx)
	if err != nil {
		return 0, 0, err
	}
	if !newest.Valid || nowNS >= newest.Int64 {
		return nowNS, expiresNS, nil
	}
	return newest.Int64, math.MaxInt64, nil
}

// heldWhere says which entries of the trash the clock guard held: at the largest time the catalog holds, which a
// retention from the time they carry, ?1 nanoseconds, would not reach. One a retention so long reaches is that
// retention's own, and keeps it.
const heldWhere = `t.expires_ns = 9223372036854775807 AND t.deleted_ns <= 9223372036854775807 - ?1`

// TrashHeldByClock says whether an entry the clock guard held waits for its retention, as the clock is right again:
// a purge is then due, to give it (specs.md §15.6).
func TrashHeldByClock(ctx context.Context, db *sql.DB, retention time.Duration) (bool, error) {
	var held bool
	q := `SELECT EXISTS(SELECT 1 FROM trash t JOIN ops o ON o.id = t.op_id WHERE ` + heldWhere + ` AND o.state = 'done')`
	if err := db.QueryRowContext(ctx, q, max(retention.Nanoseconds(), 0)).Scan(&held); err != nil {
		return false, fmt.Errorf("trash: %w", err)
	}
	return held, nil
}

// RestartHeld gives each entry the clock guard held its retention from nowNS, the time of a purge that finds the
// clock no longer behind, at the largest time the catalog holds if that is past it, and says how many it gave one
// (specs.md §15.6, §17).
func RestartHeld(ctx context.Context, db *sql.DB, nowNS int64, retention time.Duration) (int64, error) {
	r := max(retention.Nanoseconds(), 0)
	end := int64(math.MaxInt64)
	if nowNS <= math.MaxInt64-r {
		end = nowNS + r
	}
	res, err := db.ExecContext(ctx, `UPDATE trash AS t SET expires_ns = ?2 WHERE `+heldWhere, r, end)
	if err != nil {
		return 0, fmt.Errorf("trash: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("trash: %w", err)
	}
	return n, nil
}
