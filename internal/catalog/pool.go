package catalog

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/schema"
)

// Create makes a catalog for a pool, with its folder, if it does not exist, and reports whether it
// did. It may run again, and refuses a catalog of another pool (specs.md §9, §25). What it makes is closed to other
// accounts whatever the umask, the folders 0750 and the database 0640, whose log and shared memory SQLite makes with
// its mode (§26).
func Create(ctx context.Context, file, poolID string) (created bool, err error) {
	existed, err := fsx.Exists(file)
	if err != nil {
		return false, fmt.Errorf("catalog %q: %w", file, err)
	}
	if existed {
		// One that has its pool is another process's to work on, and atoll init holds no lock: it is looked at as it
		// is, and nothing is brought up to date (specs.md §9, §25). One that has none is one whose making stopped
		// short, which nothing opens: it is made here.
		switch err := lookAsItIs(ctx, file, poolID); {
		case err == nil:
			return false, nil
		case !errors.Is(err, errNoPool):
			return false, err
		}
	}
	if !existed {
		if err := fsx.MkdirAllClosed(path.Dir(file)); err != nil {
			return false, fmt.Errorf("catalog %q: %w", file, err)
		}
		if err := fsx.CreateClosed(file); err != nil && !errors.Is(err, fs.ErrExist) {
			return false, fmt.Errorf("catalog %q: %w", file, err)
		}
	}
	db, err := Open(ctx, file)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err := writeMeta(ctx, db, poolID); err != nil {
		return false, fmt.Errorf("catalog %q: %w", file, err)
	}
	return !existed, nil
}

func writeMeta(ctx context.Context, db *sql.DB, poolID string) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		current, err := metaValue(ctx, tx, "pool_id")
		switch {
		case err != nil:
			return err
		case current != nil && *current != poolID:
			return fmt.Errorf("it belongs to the pool %q, and the configuration says %q", *current, poolID)
		case current != nil:
			return ensureNumberKey(ctx, tx)
		}
		for _, row := range [][2]string{{"pool_id", poolID}, {"lpath_key_version", names.CollisionKeyVersion}} {
			if _, err := tx.ExecContext(ctx, "INSERT INTO meta(key, value) VALUES (?, ?)", row[0], row[1]); err != nil {
				return fmt.Errorf("meta: %w", err)
			}
		}
		return ensureNumberKey(ctx, tx)
	})
}

// numberKeyRow is the row of meta that holds the key of the inode numbers of Atoll's own view: 32 bytes drawn at
// random when the catalog is made, in hexadecimal, lower case (specs.md §9, §21.2).
const numberKeyRow = "view_number_key"

// ensureNumberKey draws the key of the view's inode numbers where the catalog holds none, as one a release before the
// key made, or holds what is no key. A key that is there stays: the numbers are the same from a mount to the next.
func ensureNumberKey(ctx context.Context, tx *sql.Tx) error {
	current, err := metaValue(ctx, tx, numberKeyRow)
	if err != nil {
		return err
	}
	if current != nil {
		if _, ok := parseNumberKey(*current); ok {
			return nil
		}
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return fmt.Errorf("the key of the view's inode numbers: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO meta(key, value) VALUES (?, ?)", numberKeyRow, hex.EncodeToString(key[:])); err != nil {
		return fmt.Errorf("meta: %w", err)
	}
	return nil
}

// parseNumberKey reads a key as its row holds it: 64 hexadecimal digits, lower case, which is what the key read
// writes back.
func parseNumberKey(text string) (key [32]byte, ok bool) {
	raw, err := hex.DecodeString(text)
	if err != nil || len(raw) != len(key) || hex.EncodeToString(raw) != text {
		return key, false
	}
	copy(key[:], raw)
	return key, true
}

// ViewNumberKey is the key of the inode numbers of Atoll's own view, which the catalog of a pool holds from the time
// it is made, or from its first opening by a release that has the key (specs.md §9, §21.2). It is a secret of the
// pool: who has it can make a name of the number of another, and no command prints it.
func ViewNumberKey(ctx context.Context, db *sql.DB) ([32]byte, error) {
	var text string
	err := db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", numberKeyRow).Scan(&text)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return [32]byte{}, fmt.Errorf("meta: no %s: the catalog draws one when a command opens it", numberKeyRow)
	case err != nil:
		return [32]byte{}, fmt.Errorf("meta: %w", err)
	}
	key, ok := parseNumberKey(text)
	if !ok {
		return [32]byte{}, fmt.Errorf("meta: %s is not 64 hexadecimal digits: the catalog draws another when a command opens it", numberKeyRow)
	}
	return key, nil
}

// rowReader reads a row: a transaction, or the catalog itself where nothing is written.
type rowReader interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func metaValue(ctx context.Context, tx rowReader, key string) (*string, error) {
	var value string
	err := tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", key).Scan(&value)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil //nolint:nilnil // no value is an answer here
	case err != nil:
		return nil, fmt.Errorf("meta: %w", err)
	}
	return &value, nil
}

// Missing is the answer for a catalog that is not there, which says what makes one: OpenPool's, and that of a command
// that finds no catalog to take the lock of before it opens it.
func Missing(file string) error {
	return fmt.Errorf("catalog %q: it does not exist: run atoll init", file)
}

// OpenPool opens the catalog of a pool, which atoll init created, for a process that holds the catalog's lock: a
// catalog that does not exist or that belongs to another pool is refused, so a mistyped path cannot start again from
// nothing in silence. Its schema is brought up to date, and keys computed by another version are computed again
// (specs.md §9, §15.8, §25). What holds no lock opens it with OpenPoolAsItIs.
func OpenPool(ctx context.Context, file, poolID string) (*sql.DB, error) {
	existed, err := fsx.Exists(file)
	if err != nil {
		return nil, fmt.Errorf("catalog %q: %w", file, err)
	}
	if !existed {
		return nil, Missing(file)
	}
	db, err := Open(ctx, file)
	if err != nil {
		return nil, err
	}
	if err := checkMeta(ctx, db, poolID); err != nil {
		return nil, errors.Join(fmt.Errorf("catalog %q: %w", file, err), db.Close())
	}
	return db, nil
}

// errNoPool is the answer for a catalog whose making never ended: atoll init ends it.
var errNoPool = errors.New("it has no pool: run atoll init")

// OpenPoolAsItIs opens the catalog of a pool for a process that does not hold the catalog's lock: what OpenPool
// refuses is refused, and nothing is brought up to date. A catalog whose schema is that of a release before this one,
// or whose keys another version computed, is refused with ErrBehind: the daemon when it starts, or a command that
// takes the lock, brings it up to date, and a command that only reads does not change the catalog under a daemon of
// the release before, which would refuse it from then on (specs.md §9, §25; the maintainer, 2026-12-10). No
// transaction is begun, which would take the catalog's write lock, but to draw the key of the view's inode numbers
// where a catalog up to date holds none: one row, which the first command that opens it writes whatever it holds
// (specs.md §9; the maintainer, 2026-12-09).
func OpenPoolAsItIs(ctx context.Context, file, poolID string) (*sql.DB, error) {
	existed, err := fsx.Exists(file)
	if err != nil {
		return nil, fmt.Errorf("catalog %q: %w", file, err)
	}
	if !existed {
		return nil, Missing(file)
	}
	db, err := connect(file)
	if err != nil {
		return nil, err
	}
	if err := asItIs(ctx, db, poolID); err != nil {
		return nil, errors.Join(fmt.Errorf("catalog %q: %w", file, err), db.Close())
	}
	return db, nil
}

// lookAsItIs is what OpenPoolAsItIs checks, of a catalog it does not keep open.
func lookAsItIs(ctx context.Context, file, poolID string) error {
	db, err := OpenPoolAsItIs(ctx, file, poolID)
	if err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("catalog %q: %w", file, err)
	}
	return nil
}

// asItIs checks a catalog without bringing it up to date: its pragmas, its schema's version, its pool, and what its
// meta rows say computed its keys. The pool comes before the version, so that a catalog of another pool, or of none,
// is said so whatever made it, and the key of the view's inode numbers last, so that nothing is written to a catalog
// that is refused.
func asItIs(ctx context.Context, db *sql.DB, poolID string) error {
	list, err := schema.Migrations()
	if err != nil {
		return err
	}
	var current, latest int
	if err := whileBusy(ctx, func() (err error) {
		if err := checkPragmas(ctx, db); err != nil {
			return err
		}
		current, latest, err = versions(ctx, db, list)
		return err
	}); err != nil {
		return err
	}
	if current == 0 {
		// No migration ran: there is no meta to read.
		return errNoPool
	}
	pool, err := metaValue(ctx, db, "pool_id")
	switch {
	case err != nil:
		return err
	case pool == nil:
		return errNoPool
	case *pool != poolID:
		return fmt.Errorf("it belongs to the pool %q, and the configuration says %q", *pool, poolID)
	case current < latest:
		return fmt.Errorf("%w: its schema is version %d, and this version of Atoll has %d", ErrBehind, current, latest)
	}
	version, err := metaValue(ctx, db, "lpath_key_version")
	switch {
	case err != nil:
		return err
	case version == nil || *version != names.CollisionKeyVersion:
		return fmt.Errorf("%w: another version computed the keys of its names", ErrBehind)
	}
	key, err := metaValue(ctx, db, numberKeyRow)
	if err != nil {
		return err
	}
	if key != nil {
		if _, ok := parseNumberKey(*key); ok {
			return nil
		}
	}
	return inTransaction(ctx, db, func(tx *sql.Tx) error { return ensureNumberKey(ctx, tx) })
}

func checkMeta(ctx context.Context, db *sql.DB, poolID string) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		pool, err := metaValue(ctx, tx, "pool_id")
		switch {
		case err != nil:
			return err
		case pool == nil:
			return errNoPool
		case *pool != poolID:
			return fmt.Errorf("it belongs to the pool %q, and the configuration says %q", *pool, poolID)
		}
		if err := ensureNumberKey(ctx, tx); err != nil {
			return err
		}
		version, err := metaValue(ctx, tx, "lpath_key_version")
		if err != nil {
			return err
		}
		if version != nil && *version == names.CollisionKeyVersion {
			return nil
		}
		return recomputeKeys(ctx, tx)
	})
}

// recomputeKeys runs when the catalog's keys come from another implementation or release: such
// keys are never compared (specs.md §15.8).
func recomputeKeys(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []string{"files", "entries"} {
		if err := recomputeTable(ctx, tx, table); err != nil {
			return fmt.Errorf("keys of %s: %w", table, err)
		}
	}
	if err := recomputeOldKeys(ctx, tx); err != nil {
		return fmt.Errorf("keys of copies: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO meta(key, value) VALUES ('lpath_key_version', ?)", names.CollisionKeyVersion); err != nil {
		return fmt.Errorf("meta: %w", err)
	}
	return nil
}

func recomputeTable(ctx context.Context, tx *sql.Tx, table string) error {
	// The table's name comes from the list above.
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT lpath FROM "+table)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var paths [][]byte
	for rows.Next() {
		var p []byte
		if err := rows.Scan(&p); err != nil {
			return fmt.Errorf("read: %w", err)
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	for _, p := range paths {
		if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET lpath_key = ? WHERE lpath = ?", keyOf(string(p)), p); err != nil {
			return fmt.Errorf("write: %w", err)
		}
	}
	return nil
}

func recomputeOldKeys(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT old_lpath FROM copies WHERE old_lpath IS NOT NULL")
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var paths [][]byte
	for rows.Next() {
		var p []byte
		if err := rows.Scan(&p); err != nil {
			return fmt.Errorf("read: %w", err)
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	for _, p := range paths {
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET old_lpath_key = ? WHERE old_lpath = ?", keyOf(string(p)), p); err != nil {
			return fmt.Errorf("write: %w", err)
		}
	}
	return nil
}

// keyOf gives lpath_key, or NULL for a path that is not valid UTF-8.
func keyOf(p string) sql.NullString {
	key, ok := names.CollisionKey(p)
	return sql.NullString{String: key, Valid: ok}
}

// Disk is one disk of the configuration, with what a mount check found. Seen says that the check
// confirmed it, so Capacity, Free and LastSeenNS are worth recording.
type Disk struct {
	ID         string
	UUID       string
	FS         string
	Mount      string
	Root       string
	Workdir    string
	Role       string
	Position   int
	Domain     string // empty when the disk forms its own domain
	Tags       []string
	State      string
	Seen       bool
	Capacity   int64
	Free       int64
	LastSeenNS int64
	// TimePrecisionNS is how finely the disk holds a time (specs.md §9), 0 when no check read it.
	TimePrecisionNS int64
	// HasCapacity says that a scan recorded Capacity: it is 0 when none did.
	HasCapacity bool
	// SmartJSON is the disk's last reading of SMART, as smart_json holds it: empty when none was recorded (specs.md
	// §23). Disks gives it; SyncDisks keeps what is there.
	SmartJSON string
	// NamesDisagree counts the operations the last reprise on the disk left planned as a name and its file's record
	// disagree there (specs.md §17.2).
	NamesDisagree int
	// LinksUnnamed counts the links of the guard whose data nothing names, as the guard's last run found them (§17).
	LinksUnnamed int
	// Device holds the physical disks it lives on, as the last start found them, joined by a comma: empty until one
	// did (R-06).
	Device string
	// MarkerSeen says that the disk's own marker was seen, MarkerSeenNS when first: from then on, a confirmation that
	// finds none makes the disk readonly, no-marker (specs.md §9, §10). Disks gives it; SyncDisks keeps what is there.
	MarkerSeen   bool
	MarkerSeenNS int64
}

// SyncDisks rewrites the disks from the configuration, which wins (specs.md §9). A disk it no longer
// lists is retired, after the others, and what the catalog knows about a disk's copies is never read
// against another disk.
func SyncDisks(ctx context.Context, db *sql.DB, list []Disk) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error { return syncAll(ctx, tx, list) })
}

// syncAll records the list, and retires every other disk.
func syncAll(ctx context.Context, tx *sql.Tx, list []Disk) error {
	for i := range list {
		if err := syncOne(ctx, tx, &list[i]); err != nil {
			return fmt.Errorf("disk %q: %w", list[i].ID, err)
		}
	}
	if err := retireOthers(ctx, tx, list); err != nil {
		return err
	}
	return stopWaitingForLost(ctx, tx)
}

const neverReadSQL = "(SELECT id FROM disks WHERE state IN ('failed', 'retired'))"

func stopWaitingForLost(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "UPDATE jobs SET state = ? WHERE kind = 'replicate' AND state = ? AND dst_disk IN "+neverReadSQL, JobQueued, JobRunning); err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	return nil
}

// TrySyncDisks says whether SyncDisks would take the list, and writes nothing: atoll disk add asks before it
// changes the configuration (specs.md §9).
func TrySyncDisks(ctx context.Context, db *sql.DB, list []Disk) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // nothing it did may stay
	return syncAll(ctx, tx, list)
}

// DisksIfSynced gives every disk as Disks would once SyncDisks had recorded the list, and writes nothing: what a run
// that records nothing reads of the disks its mount check found, atoll scrub --dry-run, which takes no lock
// (specs.md §25). It refuses what SyncDisks refuses.
func DisksIfSynced(ctx context.Context, db *sql.DB, list []Disk) ([]Disk, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // nothing it did may stay
	if err := syncAll(ctx, tx, list); err != nil {
		return nil, err
	}
	return disksOf(ctx, tx)
}

func syncOne(ctx context.Context, tx *sql.Tx, d *Disk) error {
	rows, err := tx.QueryContext(ctx, "SELECT id, fs_uuid FROM disks WHERE id = ? OR fs_uuid = ?", d.ID, d.UUID)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var clashes []string
	for rows.Next() {
		var id, uuid string
		if err := rows.Scan(&id, &uuid); err != nil {
			return fmt.Errorf("read: %w", err)
		}
		if id != d.ID || uuid != d.UUID {
			clashes = append(clashes, id)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	if err := checkPlaces(ctx, tx, d); err != nil {
		return err
	}
	for _, id := range clashes {
		holds, err := holdsAnything(ctx, tx, id)
		if err != nil {
			return err
		}
		if holds {
			return fmt.Errorf("the catalog has copies on the disk %q with another identifier or id: use atoll disk replace, or put the configuration back", id)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM disks WHERE id = ?", id); err != nil {
			return fmt.Errorf("write: %w", err)
		}
	}
	tags := d.Tags
	if tags == nil {
		tags = []string{}
	}
	tagsJSON, err := json.Marshal(tags)
	if err != nil {
		return fmt.Errorf("tags: %w", err)
	}
	domain := sql.NullString{String: d.Domain, Valid: d.Domain != ""}
	capacity, free, lastSeen := sql.NullInt64{}, sql.NullInt64{}, sql.NullInt64{}
	if d.Seen {
		capacity = sql.NullInt64{Int64: d.Capacity, Valid: true}
		free = sql.NullInt64{Int64: d.Free, Valid: true}
		lastSeen = sql.NullInt64{Int64: d.LastSeenNS, Valid: true}
	}
	// A check that did not read the head keeps what an earlier one read.
	precision := sql.NullInt64{Int64: d.TimePrecisionNS, Valid: d.TimePrecisionNS > 0}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, domain, tags, capacity_bytes, free_bytes, state, last_seen_ns, time_precision_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			fs_uuid = excluded.fs_uuid, fs_type = excluded.fs_type, mount_path = excluded.mount_path,
			root = excluded.root, workdir = excluded.workdir, role = excluded.role,
			position = excluded.position, domain = excluded.domain, tags = excluded.tags,
			capacity_bytes = COALESCE(excluded.capacity_bytes, capacity_bytes),
			free_bytes = COALESCE(excluded.free_bytes, free_bytes),
			state = CASE WHEN excluded.state = 'online' AND state = 'standby' THEN state ELSE excluded.state END,
			last_seen_ns = COALESCE(excluded.last_seen_ns, last_seen_ns),
			time_precision_ns = COALESCE(excluded.time_precision_ns, time_precision_ns)`,
		d.ID, d.UUID, d.FS, d.Mount, d.Root, d.Workdir, d.Role, d.Position, domain, string(tagsJSON), capacity, free, d.State, lastSeen, precision)
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

// checkPlaces refuses another root or work folder for a disk that holds anything: the catalog's paths
// are relative to them, so a copy would read as absent and an entry of the trash as gone (specs.md
// §9, §17.2).
func checkPlaces(ctx context.Context, tx *sql.Tx, d *Disk) error {
	var root, workdir string
	err := tx.QueryRowContext(ctx, "SELECT root, workdir FROM disks WHERE id = ?", d.ID).Scan(&root, &workdir)
	switch {
	case isNoRows(err):
		return nil
	case err != nil:
		return fmt.Errorf("read: %w", err)
	case root == d.Root && workdir == d.Workdir:
		return nil
	}
	holds, err := holdsAnything(ctx, tx, d.ID)
	if err != nil {
		return err
	}
	if holds {
		return fmt.Errorf("the catalog has copies or a trash on it at the root %q and the work folder %q: put the configuration back", root, workdir)
	}
	return nil
}

func holdsAnything(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var holds bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM copies WHERE disk_id = ?1) OR EXISTS(SELECT 1 FROM entries WHERE disk_id = ?1)
			OR EXISTS(SELECT 1 FROM trash WHERE disk_id = ?1) OR EXISTS(SELECT 1 FROM ops WHERE disk_id = ?1 AND state = 'planned')`, id).Scan(&holds)
	if err != nil {
		return false, fmt.Errorf("read: %w", err)
	}
	return holds, nil
}

func retireOthers(ctx context.Context, tx *sql.Tx, list []Disk) error {
	listed := make(map[string]bool, len(list))
	for i := range list {
		listed[list[i].ID] = true
	}
	rows, err := tx.QueryContext(ctx, "SELECT id FROM disks ORDER BY id")
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var others []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("read: %w", err)
		}
		if !listed[id] {
			others = append(others, id)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	for i, id := range others {
		if _, err := tx.ExecContext(ctx, "UPDATE disks SET state = 'retired', position = ? WHERE id = ?", len(list)+i, id); err != nil {
			return fmt.Errorf("write: %w", err)
		}
	}
	return nil
}

// SetDiskState records what became of a disk during a scan.
func SetDiskState(ctx context.Context, db *sql.DB, id, state string) error {
	if _, err := db.ExecContext(ctx, "UPDATE disks SET state = ? WHERE id = ?", state, id); err != nil {
		return fmt.Errorf("disk %q: %w", id, err)
	}
	return nil
}

// SetSpin records whether a disk the mount check finds online is in standby, as the daemon's check tells (specs.md
// §10). It says false when the catalog holds the disk in no state of the two: missing, readonly, draining or failed,
// which the passes write, or not at all. A sync of the disks keeps standby where its own check finds the disk mounted,
// as no command's check can tell a disk asleep.
func SetSpin(ctx context.Context, db *sql.DB, id string, standby bool) (bool, error) {
	state := "online"
	if standby {
		state = "standby"
	}
	res, err := db.ExecContext(ctx, "UPDATE disks SET state = ? WHERE id = ? AND state IN ('online', 'standby')", state, id)
	if err != nil {
		return false, fmt.Errorf("disk %q: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("disk %q: %w", id, err)
	}
	return n == 1, nil
}

// inTransaction commits what fn did, or nothing.
func inTransaction(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // after a commit there is nothing to roll back
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// SetNamesDisagree records what a reprise on a disk found of names and records that disagree: the operations it left
// planned for that, 0 once it resolved them all (specs.md §17.2).
func SetNamesDisagree(ctx context.Context, db *sql.DB, disk string, ops int) error {
	if _, err := db.ExecContext(ctx, "UPDATE disks SET names_disagree = ? WHERE id = ? AND names_disagree <> ?", ops, disk, ops); err != nil {
		return fmt.Errorf("disk %s: %w", disk, err)
	}
	return nil
}
