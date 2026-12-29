package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// What a look limited to the names the watcher gave reads of the catalog (specs.md §15.13): the rows at or below those
// names, and those of the inodes it found there, wherever their names are. Each read goes through an index, by path
// or by inode, so that such a look costs what it looked at, never the size of the disk.

// atOrBelow runs a query twice for a name: once with cond as "<column> = ?<n>", for the name itself, and once as the
// range of what is below it, so that each goes through the index on that column, where an OR of the two reads every row.
// args holds the query's own arguments, then the name's.
func atOrBelow(query, column string, n int, name string, args []any, each func(query string, args []any) error) error {
	lo, hi := folderRange(name)
	exact := strings.ReplaceAll(query, "<cond>", fmt.Sprintf("%s = ?%d", column, n))
	if err := each(exact, append(slices.Clip(args), []byte(name))); err != nil {
		return err
	}
	below := strings.ReplaceAll(query, "<cond>", fmt.Sprintf("%s >= ?%d AND %s < ?%d", column, n, column, n+1))
	return each(below, append(slices.Clip(args), lo, hi))
}

// TopNames gives the names in byte order, each once, leaving out those at or below another: a name covers what is below
// it.
func TopNames(names []string) []string {
	list := slices.Clone(names)
	slices.Sort(list)
	list = slices.Compact(list)
	out := list[:0]
	for _, n := range list {
		if len(out) == 0 || !pathAtOrBelow(n, out[len(out)-1]) {
			out = append(out, n)
		}
	}
	return out
}

// EachKnownCopyAt is EachKnownCopy for the copies at or below some names of a disk: in the byte order of the names they
// sit at, a copy at its file's name before one left behind at the same name.
func EachKnownCopyAt(ctx context.Context, db *sql.DB, disk string, names []string, fn func(*KnownCopy)) error {
	var settled, behind []KnownCopy
	for _, name := range TopNames(names) {
		err := atOrBelow(`
			SELECT f.lpath, `+knownColumns+`
			FROM files f CROSS JOIN copies c ON c.file_id = f.id AND c.disk_id = ?1
			WHERE <cond> AND c.old_lpath IS NULL AND c.state <> 'pending'`, "f.lpath", 2, name, []any{disk},
			func(query string, args []any) error { return eachKnown(ctx, db, false, &settled, query, args...) })
		if err != nil {
			return fmt.Errorf("copies of %q: %w", disk, err)
		}
		// Few copies are left behind their file's name: those of a disk are read whole, and kept when below the name.
		var all []KnownCopy
		err = eachKnown(ctx, db, true, &all, `
			SELECT c.old_lpath, `+knownColumns+`, f.lpath
			FROM copies c JOIN files f ON f.id = c.file_id
			WHERE c.disk_id = ?1 AND c.old_lpath IS NOT NULL AND c.state <> 'pending'`, disk)
		if err != nil {
			return fmt.Errorf("copies of %q: %w", disk, err)
		}
		for i := range all {
			if pathAtOrBelow(all[i].Path, name) {
				behind = append(behind, all[i])
			}
		}
	}
	all := slices.Concat(settled, behind)
	slices.SortStableFunc(all, func(a, b KnownCopy) int { return cmp.Compare(a.Path, b.Path) })
	for i := range all {
		fn(&all[i])
	}
	return nil
}

// eachKnown reads rows of known copies into a list, the file's own name last for a copy left behind.
func eachKnown(ctx context.Context, db *sql.DB, isBehind bool, list *[]KnownCopy, query string, args ...any) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k KnownCopy
		if err := scanPlaced(rows, &k, isBehind); err != nil {
			return err
		}
		*list = append(*list, k)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// KnownCopiesByKey gives the copies of a disk that have one of these inodes, through the index copies_by_inode: where
// a file a look found at a name with no row may have come from.
func KnownCopiesByKey(ctx context.Context, db *sql.DB, disk string, keys []string) ([]KnownCopy, error) {
	var out []KnownCopy
	for _, key := range slices.Compact(slices.Sorted(slices.Values(keys))) {
		err := eachKnown(ctx, db, true, &out, `
			SELECT COALESCE(c.old_lpath, f.lpath), `+knownColumns+`, f.lpath
			FROM copies c JOIN files f ON f.id = c.file_id
			WHERE c.disk_id = ?1 AND c.file_key = ?2 AND c.state <> 'pending'`, disk, key)
		if err != nil {
			return nil, fmt.Errorf("copies of %q: %w", disk, err)
		}
	}
	return out, nil
}

// FileOfKey gives the file whose copy on a disk has an inode, its files.id, 0 for none: of the copies of that disk with
// that file key, but one to be made, those of the same birth time where both are known, an inode reused being another
// file's; the one placed at path where there are several, and none when none of them is (Tree.FileAt).
func FileOfKey(ctx context.Context, db *sql.DB, disk, path, key string, bornNS int64, hasBorn bool) (int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.file_id, COALESCE(c.old_lpath, f.lpath), c.btime_ns
		FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ? AND c.file_key = ? AND c.state <> 'pending' ORDER BY c.file_id`, disk, key)
	if err != nil {
		return 0, fmt.Errorf("copies of %q: %w", disk, err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	var at int64
	for rows.Next() {
		var id int64
		var place []byte
		var btime sql.NullInt64
		if err := rows.Scan(&id, &place, &btime); err != nil {
			return 0, fmt.Errorf("copies of %q: %w", disk, err)
		}
		if hasBorn && btime.Valid && btime.Int64 != bornNS {
			continue
		}
		ids = append(ids, id)
		if string(place) == path {
			at = id
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("copies of %q: %w", disk, err)
	}
	if len(ids) == 1 {
		return ids[0], nil
	}
	return at, nil
}

func MadeByAtollAt(ctx context.Context, db *sql.DB, disk, path, key string) (bool, error) {
	var made bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ? AND c.file_key = ? AND c.state <> 'pending' AND c.created_by = 'atoll' AND COALESCE(c.old_lpath, f.lpath) = ?)`,
		disk, key, []byte(path)).Scan(&made)
	if err != nil {
		return false, fmt.Errorf("copy at %q on %q: %w", path, disk, err)
	}
	return made, nil
}

func PlacesOfCopy(ctx context.Context, db *sql.DB, id int64, disk string) (path string, places []string, err error) {
	var file, place, sent []byte
	err = db.QueryRowContext(ctx, `SELECT f.lpath, COALESCE(c.old_lpath, f.lpath), (SELECT o.path2 FROM ops o
			WHERE o.kind = 'rename' AND o.state = 'planned' AND o.disk_id = c.disk_id AND o.file_key = c.file_key AND o.path = COALESCE(c.old_lpath, f.lpath)
				AND NOT EXISTS (SELECT 1 FROM view_ops v WHERE v.rename_op_id = o.id) ORDER BY o.id DESC LIMIT 1)
		FROM files f JOIN copies c ON c.file_id = f.id WHERE f.id = ? AND c.disk_id = ?`, id, disk).Scan(&file, &place, &sent)
	if isNoRows(err) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("copy of file %d on %q: %w", id, disk, err)
	}
	places = []string{string(place)}
	if sent != nil {
		places = append(places, string(sent))
	}
	return string(file), places, nil
}

const copiesPlacedAtSQL = `
		SELECT COALESCE(c.old_lpath, f.lpath), ` + knownColumns + `, f.lpath
		FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ?1 AND c.file_id IN (SELECT file_id FROM copies WHERE disk_id = ?1 AND old_lpath = ?2 UNION SELECT id FROM files WHERE lpath = ?2)
			AND (c.old_lpath = ?2 OR c.old_lpath IS NULL AND f.lpath = ?2) AND c.state <> 'pending'
		ORDER BY f.id`

// CopiesPlacedAt gives the copies of a disk the catalog places at a path (CopyPlacedOn), but for one to be made there.
func CopiesPlacedAt(ctx context.Context, db *sql.DB, disk, path string) ([]KnownCopy, error) {
	var out []KnownCopy
	err := eachKnown(ctx, db, true, &out, copiesPlacedAtSQL, disk, []byte(path))
	if err != nil {
		return nil, fmt.Errorf("copies of %q: %w", disk, err)
	}
	return out, nil
}

// EachFolderRowAt is EachFolderRow for the folders at or below some names of a disk, in byte order.
func EachFolderRowAt(ctx context.Context, db *sql.DB, disk string, names []string, fn func(*EntryIdentity)) error {
	var list []EntryIdentity
	for _, name := range TopNames(names) {
		err := atOrBelow("SELECT lpath, file_key, btime_ns FROM entries WHERE disk_id = ?1 AND kind = 'dir' AND <cond>", "lpath", 2, name, []any{disk},
			func(query string, args []any) error {
				rows, err := db.QueryContext(ctx, query, args...)
				if err != nil {
					return fmt.Errorf("%w", err)
				}
				list, err = appendIdentities(rows, list)
				return err
			})
		if err != nil {
			return fmt.Errorf("folders of %q: %w", disk, err)
		}
	}
	slices.SortFunc(list, func(a, b EntryIdentity) int { return cmp.Compare(a.Path, b.Path) })
	for i := range list {
		fn(&list[i])
	}
	return nil
}

// FolderRowsByKey gives the folder rows of a disk that have one of these inodes: where a folder a look found with no row
// may have come from.
func FolderRowsByKey(ctx context.Context, db *sql.DB, disk string, keys []string) ([]EntryIdentity, error) {
	var list []EntryIdentity
	for _, key := range slices.Compact(slices.Sorted(slices.Values(keys))) {
		rows, err := db.QueryContext(ctx, "SELECT lpath, file_key, btime_ns FROM entries WHERE disk_id = ? AND kind = 'dir' AND file_key = ?", disk, key)
		if err != nil {
			return nil, fmt.Errorf("folders of %q: %w", disk, err)
		}
		if list, err = appendIdentities(rows, list); err != nil {
			return nil, fmt.Errorf("folders of %q: %w", disk, err)
		}
	}
	return list, nil
}

func appendIdentities(rows *sql.Rows, list []EntryIdentity) ([]EntryIdentity, error) {
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p []byte
		var e EntryIdentity
		if err := rows.Scan(&p, &e.FileKey, &e.BtimeNS); err != nil {
			return nil, fmt.Errorf("%w", err)
		}
		e.Path = string(p)
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return list, nil
}

// LeftCopy is a copy of a file another copy of which a deletion may go with: its disk and the name it sits at.
type LeftCopy struct {
	Disk string
	Path string
}

// LeftOfDueDeletions gives the copies left of each file a copy of which went, its clock run out by dueNS: those that
// neither went nor wait to be made, on another disk than one that went, by disk then by name, each once. Before a
// deletion is decided, a pass looks at each, as a disk it spares reads its copies as their rows say (specs.md §15.13;
// flaw 60 of conformance/models/README.md, deletion-looks).
func LeftOfDueDeletions(ctx context.Context, db *sql.DB, dueNS int64) ([]LeftCopy, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT DISTINCT c.disk_id, COALESCE(c.old_lpath, f.lpath) FROM copies g
			JOIN copies c ON c.file_id = g.file_id AND c.disk_id != g.disk_id JOIN files f ON f.id = g.file_id
		WHERE g.gone_ns IS NOT NULL AND g.gone_ns <= ? AND g.gone_kind = 'gone' AND c.gone_ns IS NULL AND c.state != 'pending'`, dueNS)
	if err != nil {
		return nil, fmt.Errorf("copies left: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []LeftCopy
	for rows.Next() {
		var p []byte
		var l LeftCopy
		if err := rows.Scan(&l.Disk, &p); err != nil {
			return nil, fmt.Errorf("copies left: %w", err)
		}
		l.Path = string(p)
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("copies left: %w", err)
	}
	slices.SortFunc(out, func(a, b LeftCopy) int { return cmp.Or(cmp.Compare(a.Disk, b.Disk), cmp.Compare(a.Path, b.Path)) })
	return out, nil
}

// Clocked is a copy of a disk whose clock runs: the name it sits at, and what its row says became of it.
type Clocked struct {
	Path string
	Kind string
}

// ClockedCopies gives the copies of a disk whose clock runs, by the name they sit at, in byte order: what a look must
// read again for that clock to run out (specs.md §15.12, §15.13).
func ClockedCopies(ctx context.Context, db *sql.DB, disk string) ([]Clocked, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(c.old_lpath, f.lpath), c.gone_kind FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ? AND c.gone_ns IS NOT NULL`, disk)
	if err != nil {
		return nil, fmt.Errorf("copies of %q: %w", disk, err)
	}
	defer func() { _ = rows.Close() }()
	var out []Clocked
	for rows.Next() {
		var p []byte
		var kind sql.NullString
		if err := rows.Scan(&p, &kind); err != nil {
			return nil, fmt.Errorf("copies of %q: %w", disk, err)
		}
		out = append(out, Clocked{Path: string(p), Kind: kind.String})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("copies of %q: %w", disk, err)
	}
	slices.SortFunc(out, func(a, b Clocked) int { return cmp.Compare(a.Path, b.Path) })
	return out, nil
}
