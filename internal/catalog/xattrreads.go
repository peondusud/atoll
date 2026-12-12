package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// XattrRead is one read of the extended attributes of the user. namespace of a file or a folder of a disk, by a look,
// with view.xattrs_from_catalog (specs.md §9, §21.2): of the inode FileKey at Path, whose change time was CtimeNS before
// it and after it, begun at ReadNS or later. Attrs is the set it found, empty for none.
type XattrRead struct {
	Path    string
	FileKey string
	CtimeNS int64
	ReadNS  int64
	Attrs   map[string][]byte
}

// XattrKnown is what the catalog holds of a read of a name, which a look compares with what it finds there to read it
// again or not.
type XattrKnown struct {
	FileKey string
	CtimeNS int64
	ReadNS  int64
}

// XattrLook is what a look read of the attributes of a disk, with view.xattrs_from_catalog (specs.md §21.2). Settled is
// the id of view_ops at and below which every operation of the view was done with when the look began (ViewSettled): a
// read at a path that a later one touches says nothing, as the look may have read it before that operation changed it,
// and is not kept. Seen holds the path of every file and every folder the look found, whose rows stay, read again or
// not.
type XattrLook struct {
	Settled int64
	Read    []XattrRead
	Seen    map[string]bool
}

// XattrServed is a read of a file's or a folder's attributes that the catalog still vouches for as what the disk holds,
// as the inode and the change time it was read at are those the catalog holds there (specs.md §21.2). ReadNS and
// CtimeNS say whether a change in the same tick of the disk's clock could have followed the read unseen, which
// PrecisionNS, the disk's time precision, 0 when no check read it, says together with them.
type XattrServed struct {
	Attrs       map[string][]byte
	CtimeNS     int64
	ReadNS      int64
	PrecisionNS int64
}

// ViewSettled gives the id of view_ops at and below which every operation of the view is done with, none planned nor
// held open: the last id when none is, 0 when there is no operation at all. A look takes it before it reads anything.
func ViewSettled(ctx context.Context, db *sql.DB) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, `SELECT COALESCE((SELECT min(id) - 1 FROM view_ops WHERE state IN ('planned', 'open')),
		(SELECT max(id) FROM view_ops), 0)`).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("view journal: %w", err)
	}
	return id, nil
}

// XattrReadsOf gives what the catalog holds of the reads of a disk's attributes, by path: of the whole disk with names
// nil, of what is at or below one of them otherwise, as a look limited to the names the watcher gave reads only those.
func XattrReadsOf(ctx context.Context, db *sql.DB, disk string, names []string) (map[string]XattrKnown, error) {
	out := map[string]XattrKnown{}
	each := func(query string, args []any) error {
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("attributes read: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var path []byte
			var k XattrKnown
			if err := rows.Scan(&path, &k.FileKey, &k.CtimeNS, &k.ReadNS); err != nil {
				return fmt.Errorf("attributes read: %w", err)
			}
			out[string(path)] = k
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("attributes read: %w", err)
		}
		return nil
	}
	const query = "SELECT lpath, file_key, ctime_ns, read_ns FROM xattr_reads WHERE disk_id = ?1"
	if names == nil {
		return out, each(query, []any{disk})
	}
	for _, name := range TopNames(names) {
		if err := atOrBelow(query+" AND <cond>", "lpath", 2, name, []any{disk}, each); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// XattrReadsAt gives what the catalog holds of the reads of a disk's attributes at some paths, and only there: the
// folders above the names a look was given, which it finds again on its way to them.
func XattrReadsAt(ctx context.Context, db *sql.DB, disk string, paths []string) (map[string]XattrKnown, error) {
	out := map[string]XattrKnown{}
	for _, p := range paths {
		var k XattrKnown
		err := db.QueryRowContext(ctx, "SELECT file_key, ctime_ns, read_ns FROM xattr_reads WHERE disk_id = ? AND lpath = ?", disk, []byte(p)).
			Scan(&k.FileKey, &k.CtimeNS, &k.ReadNS)
		switch {
		case isNoRows(err):
			continue
		case err != nil:
			return nil, fmt.Errorf("attributes read: %w", err)
		}
		out[p] = k
	}
	return out, nil
}

// dropXattrReadAtSQL and dropXattrReadsBelowSQL take out the reads at a path, and below it, on every disk: what an
// operation of the view touches. Each read's disk is one the catalog holds (its foreign key), so that naming them all
// lets SQLite seek the table's key, disk then path, for each, where a condition on the path alone read every row of
// the pool at each operation of the view.
const (
	dropXattrReadAtSQL     = "DELETE FROM xattr_reads WHERE disk_id IN (SELECT id FROM disks) AND lpath = ?1"
	dropXattrReadsBelowSQL = "DELETE FROM xattr_reads WHERE disk_id IN (SELECT id FROM disks) AND lpath >= ?1 AND lpath < ?2"
)

// dropXattrReadsQueries are the statements dropXattrReads runs, for a test to read their plans.
var dropXattrReadsQueries = []string{dropXattrReadAtSQL, dropXattrReadsBelowSQL}

// dropXattrReads takes out the reads at each path and below it, on every disk, as an operation of the view journaled
// may change what they read (specs.md §21.2): its values go with them.
func dropXattrReads(ctx context.Context, tx *sql.Tx, paths ...string) error {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, dropXattrReadAtSQL, []byte(p)); err != nil {
			return fmt.Errorf("attributes read: %w", err)
		}
		lo, hi := folderRange(p)
		if _, err := tx.ExecContext(ctx, dropXattrReadsBelowSQL, lo, hi); err != nil {
			return fmt.Errorf("attributes read: %w", err)
		}
	}
	return nil
}

// writeXattrs writes what a look read of a disk's attributes (specs.md §21.2). With none, view.xattrs_from_catalog
// off, a walk of the whole disk takes every read of it out, and a look at names leaves them. Otherwise each read it
// made takes the place of what was there, but at a path an operation of the view touched since the look began; and a
// read of a name the look covered and did not find goes.
func writeXattrs(ctx context.Context, tx *sql.Tx, disk string, w *Walk) error {
	x := w.Xattrs
	if x == nil {
		if w.Names != nil {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM xattr_reads WHERE disk_id = ?", disk); err != nil {
			return fmt.Errorf("attributes read: %w", err)
		}
		return nil
	}
	touched, err := viewPathsAfter(ctx, tx, x.Settled)
	if err != nil {
		return err
	}
	var gone [][]byte
	notSeen := func(query string, args []any) error {
		below, err := entriesNotSeen(ctx, tx, x.Seen, query, args...)
		gone = append(gone, below...)
		return err
	}
	const query = "SELECT lpath FROM xattr_reads WHERE disk_id = ?1"
	if w.Names == nil {
		if err := notSeen(query, []any{disk}); err != nil {
			return err
		}
	}
	for _, name := range TopNames(w.Names) {
		if err := atOrBelow(query+" AND <cond>", "lpath", 2, name, []any{disk}, notSeen); err != nil {
			return err
		}
	}
	for _, p := range gone {
		if _, err := tx.ExecContext(ctx, "DELETE FROM xattr_reads WHERE disk_id = ? AND lpath = ?", disk, p); err != nil {
			return fmt.Errorf("attributes read %q: %w", p, err)
		}
	}
	for i := range x.Read {
		r := &x.Read[i]
		if touchedAt(touched, r.Path) {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM xattr_reads WHERE disk_id = ? AND lpath = ?", disk, []byte(r.Path)); err != nil {
			return fmt.Errorf("attributes read %q: %w", r.Path, err)
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO xattr_reads(disk_id, lpath, file_key, ctime_ns, read_ns) VALUES (?, ?, ?, ?, ?)",
			disk, []byte(r.Path), r.FileKey, r.CtimeNS, r.ReadNS)
		if err != nil {
			return fmt.Errorf("attributes read %q: %w", r.Path, err)
		}
		for _, name := range slices.Sorted(maps.Keys(r.Attrs)) {
			_, err := tx.ExecContext(ctx, "INSERT INTO xattr_values(disk_id, lpath, name, value) VALUES (?, ?, ?, ?)",
				disk, []byte(r.Path), []byte(name), nonNil(r.Attrs[name]))
			if err != nil {
				return fmt.Errorf("attribute %q of %q: %w", name, r.Path, err)
			}
		}
	}
	return nil
}

// nonNil gives an empty value as an empty BLOB, never NULL.
func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

// viewPathsAfter gives the paths the operations of the view after an id touch: each one's path, and the one it moves or
// links to.
func viewPathsAfter(ctx context.Context, tx *sql.Tx, id int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT lpath, COALESCE(lpath2, x'') FROM view_ops WHERE id > ? ORDER BY id", id)
	if err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p, p2 []byte
		if err := rows.Scan(&p, &p2); err != nil {
			return nil, fmt.Errorf("view journal: %w", err)
		}
		out = append(out, string(p))
		if len(p2) > 0 {
			out = append(out, string(p2))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("view journal: %w", err)
	}
	return out, nil
}

// touchedAt says whether a path is one of the paths given, or below one.
func touchedAt(paths []string, p string) bool {
	return slices.ContainsFunc(paths, func(t string) bool { return p == t || strings.HasPrefix(p, t+"/") })
}

// viewXattrsFileSQL gives the read of a file's copy on a disk, while the catalog holds that copy at its file's path
// with the inode and the change time the read was made at.
const viewXattrsFileSQL = `
	SELECT r.ctime_ns, r.read_ns, COALESCE(d.time_precision_ns, 0) FROM xattr_reads r
	JOIN disks d ON d.id = r.disk_id
	JOIN files f ON f.lpath = r.lpath
	JOIN copies c ON c.file_id = f.id AND c.disk_id = r.disk_id AND c.file_key = r.file_key AND c.ctime_ns = r.ctime_ns
		AND c.old_lpath IS NULL AND c.gone_ns IS NULL
	WHERE r.disk_id = ? AND r.lpath = ?`

// viewXattrsFolderSQL gives the read of a folder of a disk, while the catalog holds a folder there of the inode it was
// read at.
const viewXattrsFolderSQL = `
	SELECT r.ctime_ns, r.read_ns, COALESCE(d.time_precision_ns, 0) FROM xattr_reads r
	JOIN disks d ON d.id = r.disk_id
	JOIN entries e ON e.lpath = r.lpath AND e.disk_id = r.disk_id AND e.kind = 'dir' AND e.file_key = r.file_key
	WHERE r.disk_id = ? AND r.lpath = ?`

// ViewXattrs gives the read of the attributes of a file's copy, or of a folder, on a disk that the catalog still
// vouches for (specs.md §21.2), nil when it holds none: no read, or one of another inode or change time than the copy's
// or the folder's row has now. Whether a change in the same tick of the disk's clock could have followed it is the
// caller's to say, from what XattrServed gives.
func ViewXattrs(ctx context.Context, db *sql.DB, disk, path string, folder bool) (*XattrServed, error) {
	// One snapshot: a read the view's journal or a look replaces in between is never given with another's values.
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("attributes read %q: %w", path, err)
	}
	out, err := viewXattrs(ctx, tx, disk, path, folder)
	if err := errors.Join(err, tx.Rollback()); err != nil {
		return nil, err
	}
	return out, nil
}

func viewXattrs(ctx context.Context, tx *sql.Tx, disk, path string, folder bool) (*XattrServed, error) {
	query := viewXattrsFileSQL
	if folder {
		query = viewXattrsFolderSQL
	}
	out := &XattrServed{Attrs: map[string][]byte{}}
	err := tx.QueryRowContext(ctx, query, disk, []byte(path)).Scan(&out.CtimeNS, &out.ReadNS, &out.PrecisionNS)
	switch {
	case isNoRows(err):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("attributes read %q: %w", path, err)
	}
	rows, err := tx.QueryContext(ctx, "SELECT name, value FROM xattr_values WHERE disk_id = ? AND lpath = ? ORDER BY name", disk, []byte(path))
	if err != nil {
		return nil, fmt.Errorf("attributes read %q: %w", path, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, value []byte
		if err := rows.Scan(&name, &value); err != nil {
			return nil, fmt.Errorf("attributes read %q: %w", path, err)
		}
		out.Attrs[string(name)] = nonNil(value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("attributes read %q: %w", path, err)
	}
	return out, nil
}
