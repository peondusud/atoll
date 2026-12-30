package catalog

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// The events of propagation (specs.md §9).
const (
	EventCopyGone     = "copy-gone"
	EventCopyKept     = "copy-kept"
	EventGuard        = "guard"
	EventGuardConfirm = "guard-confirm"
	EventGuardReject  = "guard-reject"
	EventGuardClear   = "guard-clear"
)

// The states of a trash job.
const (
	JobQueued   = "queued"
	JobCanceled = "canceled"
)

// DueFiles reads the files that have a copy whose name no longer holds it, by path as they stand, a
// page at a time: a file decided leaves the list, as its clock is cleared. The copies are found through the index
// copies_gone, which holds those alone: a test of each file would read every file of the pool at each pass.
func DueFiles(ctx context.Context, r *FileReader) ([]FileRow, error) {
	return r.page(ctx, `SELECT * FROM files WHERE lpath > ? AND id IN (SELECT file_id FROM copies WHERE gone_ns IS NOT NULL) ORDER BY lpath LIMIT ?`)
}

// FileAt gives the file at a path, with its copies, and nil when there is none.
func FileAt(ctx context.Context, db *sql.DB, path string) (*FileRow, error) {
	r := NewFileReader(db)
	r.after = []byte(path)
	rows, err := r.db.QueryContext(ctx, "SELECT "+fileColumns+" FROM (SELECT * FROM files WHERE lpath = ?) f LEFT JOIN copies c ON c.file_id = f.id ORDER BY c.disk_id", []byte(path))
	if err != nil {
		return nil, fmt.Errorf("files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	list, err := r.readFiles(rows, 1)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil //nolint:nilnil // no file there is an answer
	}
	return &list[0], nil
}

// FileByID gives one file, with its copies, and nil when there is none.
func FileByID(ctx context.Context, db *sql.DB, id int64) (*FileRow, error) {
	rows, err := db.QueryContext(ctx, fileByIDQuery, id)
	if err != nil {
		return nil, fmt.Errorf("files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return firstFile(NewFileReader(db), rows)
}

const fileByIDQuery = "SELECT " + fileColumns + " FROM (SELECT * FROM files WHERE id = ?) f LEFT JOIN copies c ON c.file_id = f.id ORDER BY c.disk_id"

// firstFile gives the file the rows hold, or nil when they hold none.
func firstFile(r *FileReader, rows *sql.Rows) (*FileRow, error) {
	list, err := r.readFiles(rows, 1)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil //nolint:nilnil // no file there is an answer
	}
	return &list[0], nil
}

// FileFinder reads files one at a time by id, through statements prepared once. A pass that reads thousands of them,
// as when the mass-modification guard holds every file a tool rewrote, spent most of its time preparing the same
// queries again: 95 µs a file held, measured, and 20 µs prepared.
type FileFinder struct {
	reader              *FileReader
	byID, path, running *sql.Stmt
}

// NewFileFinder prepares a FileFinder; Close releases its statements.
func NewFileFinder(ctx context.Context, db *sql.DB) (*FileFinder, error) {
	f := &FileFinder{reader: NewFileReader(db)}
	var err error
	if f.byID, err = db.PrepareContext(ctx, fileByIDQuery); err == nil {
		if f.path, err = db.PrepareContext(ctx, "SELECT lpath FROM files WHERE id = ?"); err == nil {
			f.running, err = db.PrepareContext(ctx, runningJobQuery)
		}
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("files: %w", err), f.Close())
	}
	return f, nil
}

// Close releases the statements.
func (f *FileFinder) Close() error {
	var errs []error
	for _, s := range []*sql.Stmt{f.byID, f.path, f.running} {
		if s != nil {
			errs = append(errs, s.Close())
		}
	}
	return errors.Join(errs...)
}

// ByID is FileByID.
func (f *FileFinder) ByID(ctx context.Context, id int64) (*FileRow, error) {
	rows, err := f.byID.QueryContext(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return firstFile(f.reader, rows)
}

// Path gives a file's path, and false when no file has that id.
func (f *FileFinder) Path(ctx context.Context, id int64) (string, bool, error) {
	var raw []byte
	switch err := f.path.QueryRowContext(ctx, id).Scan(&raw); {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("files: %w", err)
	}
	return string(raw), true, nil
}

const runningJobQuery = "SELECT EXISTS(SELECT 1 FROM jobs WHERE file_id = ? AND state = 'running')"

// Running says whether a job of a file is running: its operation is one a reprise could not conclude.
func (f *FileFinder) Running(ctx context.Context, fileID int64) (bool, error) {
	var running bool
	if err := f.running.QueryRowContext(ctx, fileID).Scan(&running); err != nil {
		return false, fmt.Errorf("jobs: %w", err)
	}
	return running, nil
}

// Waiting counts the copies whose clock has not run out, and says when the first does.
func Waiting(ctx context.Context, db *sql.DB, debounceNS, nowNS int64) (count int64, nextDue sql.NullInt64, err error) {
	err = db.QueryRowContext(ctx, "SELECT count(*), min(gone_ns) FROM copies WHERE gone_ns IS NOT NULL AND gone_ns > ?", nowNS-debounceNS).Scan(&count, &nextDue)
	if err != nil {
		return 0, sql.NullInt64{}, fmt.Errorf("waiting: %w", err)
	}
	if nextDue.Valid {
		nextDue.Int64 += debounceNS
	}
	return count, nextDue, nil
}

func GraceEnd(ctx context.Context, db *sql.DB, graceNS, nowNS int64) (sql.NullInt64, error) {
	var end sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT min(last_seen_ns) FROM disks WHERE state = 'missing' AND last_seen_ns > 0 AND last_seen_ns >= ?
		AND EXISTS(SELECT 1 FROM copies WHERE disk_id = disks.id)`, nowNS-graceNS).Scan(&end)
	if err != nil {
		return sql.NullInt64{}, fmt.Errorf("the disks away: %w", err)
	}
	if end.Valid {
		end.Int64 += graceNS + 1
	}
	return end, nil
}

// Unsettled gives, by id in byte order, the disks holding a copy, at its name and not pending, of a file in no conflict
// and not corrupt, another copy of which a look found moved, gone or uncertain, its clock not run out yet: what becomes
// of that file is not decided yet, and through mergerfs the user may have renamed or deleted it there (branch-settled,
// specs.md §18, §21.1). A copy that went through Atoll's own operation, own, counts for none.
func Unsettled(ctx context.Context, db *sql.DB, debounceNS, nowNS int64) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT o.disk_id FROM copies g
		JOIN files f ON f.id = g.file_id
		JOIN copies o ON o.file_id = g.file_id AND o.disk_id <> g.disk_id
		WHERE g.gone_ns IS NOT NULL AND g.gone_ns > ? AND g.gone_kind IS NOT 'own'
			AND f.state NOT IN ('conflict', 'corrupt') AND o.gone_ns IS NULL AND o.state <> 'pending'
		ORDER BY o.disk_id`, nowNS-debounceNS)
	if err != nil {
		return nil, fmt.Errorf("unsettled: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("unsettled: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("unsettled: %w", err)
	}
	return ids, nil
}

// failedNeededSQL is the condition of a failed disk ?1 that holds a copy, at its name and not pending, of a file with
// no other copy to read, ok or surplus with no clock on a disk of the JSON list ?2, none moved, gone or uncertain, and
// no deletion decided, whose trash job on that disk never runs.
const failedNeededSQL = `SELECT EXISTS(SELECT 1 FROM copies c
	WHERE c.disk_id = ?1 AND c.state <> 'pending' AND c.gone_ns IS NULL
	AND NOT EXISTS(SELECT 1 FROM copies o WHERE o.file_id = c.file_id AND o.disk_id <> ?1 AND (
		o.gone_ns IS NULL AND o.state IN ('ok', 'surplus') AND o.disk_id IN (SELECT value FROM json_each(?2))
		OR o.gone_ns IS NOT NULL AND o.gone_kind IS NOT 'own'))
	AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.file_id = c.file_id AND j.kind = 'trash' AND j.dst_disk = ?1
		AND j.reason = 'deleted' AND j.state IN ('queued', 'running')))`

// FailedNeeded says whether a failed disk's mergerfs branch is needed, readable the other disks whose branch the
// runtime branches hold: whether it holds a copy, at its name and not pending, of a file that has no other copy to read
// there, ok or surplus with no clock; none that a look found moved, gone or uncertain, as a deletion through mergerfs,
// which passes its RO branch over, may wait for deletes.debounce; and no deletion decided, whose trash job never runs
// on a failed disk (failed-branch-alone, the maintainer's remedy of 2026-12-08 for flaw 63 of
// conformance/models/README.md; specs.md §15.13, §18, §21.1). A copy that went through Atoll's own operation, own,
// counts for none.
func FailedNeeded(ctx context.Context, db *sql.DB, failed string, readable []string) (bool, error) {
	list, err := json.Marshal(append([]string{}, readable...))
	if err != nil {
		return false, fmt.Errorf("failed disk %q: %w", failed, err)
	}
	var needed bool
	if err := db.QueryRowContext(ctx, failedNeededSQL, failed, string(list)).Scan(&needed); err != nil {
		return false, fmt.Errorf("failed disk %q: %w", failed, err)
	}
	return needed, nil
}

// eventRow is the data of an event about a copy (specs.md §9).
type eventRow struct {
	Disk        string `json:"disk,omitempty"`
	Path        string `json:"path,omitempty"`
	PathB64     string `json:"path_b64,omitempty"`
	GoneNS      *int64 `json:"gone_ns,omitempty"`
	NothingLeft bool   `json:"nothing_left,omitempty"`
	// File is the id of the file a copy-gone speaks of: the link guard names a link by it, and finds there the path of
	// a file whose row went with its last copy (specs.md §17).
	File int64  `json:"file,omitempty"`
	UpTo *int64 `json:"up_to,omitempty"`
	// Answered says that a confirm of the mass-modification guard answered a modified: it counts for nothing.
	Answered bool `json:"answered,omitempty"`
	// Window is, for a modify-guard event and the answer to it, WindowDay when the day's count tripped the guard.
	Window string `json:"window,omitempty"`
	// Via, ByUID, ByPID and ByAddr say, of an answer to a guard, who gave it (Answerer): none in an answer recorded
	// before 2026-12-05.
	Via    string `json:"via,omitempty"`
	ByUID  *int64 `json:"by_uid,omitempty"`
	ByPID  *int64 `json:"by_pid,omitempty"`
	ByAddr string `json:"by_addr,omitempty"`
	// OldNewestNS is, of a rebuild event, the newest time the catalog it replaced saw, which it keeps (RecordRebuild).
	OldNewestNS *int64 `json:"old_newest_ns,omitempty"`
}

// How an answer to a guard came (Answerer.Via).
const (
	// ViaCLI is atoll guard confirm or reject, run on the machine.
	ViaCLI = "cli"
	// ViaSocket is the local API over its Unix socket.
	ViaSocket = "socket"
	// ViaTCP is the local API over api.listen, with its token.
	ViaTCP = "tcp"
)

// Answerer is who gave an answer to a guard, which its event records (specs.md §9, §15.6, §25.1): how it came, Via;
// for ViaCLI the account and the process of the command, its effective uid and its pid; for ViaSocket those the kernel
// recorded at the connection (SO_PEERCRED), which may have ended since, its number given to another; for ViaTCP the
// request's remote address, as the token alone says the answer may be given.
type Answerer struct {
	Via  string
	UID  sql.NullInt64
	PID  sql.NullInt64
	Addr string
}

// answeredBy gives the event of an answer what it says of who gave it; nil says nothing.
func (e *eventRow) answeredBy(by *Answerer) *eventRow {
	if by == nil {
		return e
	}
	e.Via, e.ByAddr = by.Via, by.Addr
	if by.UID.Valid {
		uid := by.UID.Int64
		e.ByUID = &uid
	}
	if by.PID.Valid {
		pid := by.PID.Int64
		e.ByPID = &pid
	}
	return e
}

func (e *eventRow) setPath(p string) {
	if utf8.ValidString(p) {
		e.Path = p
	} else {
		e.PathB64 = base64.StdEncoding.EncodeToString([]byte(p))
	}
}

func insertEvent(ctx context.Context, tx *sql.Tx, nowNS int64, level, kind string, data *eventRow) error {
	text, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("event: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO events(ts_ns, level, kind, data) VALUES (?, ?, ?, ?)", nowNS, level, kind, string(text)); err != nil {
		return fmt.Errorf("event: %w", err)
	}
	return nil
}

func GoneSince(ctx context.Context, db *sql.DB, disk string, fileID, sinceNS int64) (bool, error) {
	var gone bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE kind = ? AND ts_ns > ?
		AND json_extract(data, '$.disk') = ? AND json_extract(data, '$.file') = ?)`, EventCopyGone, sinceNS, disk, fileID).Scan(&gone)
	if err != nil {
		return false, fmt.Errorf("events: %w", err)
	}
	return gone, nil
}

// RowChange is what happens to the row of one copy of a file in a decision.
type RowChange struct {
	Disk string
	// Follow: it moved to the file's new path, and these come from the walk.
	Follow      bool
	FollowNlink int64
	FollowCtime sql.NullInt64 // what to record, when it should change
	Unverify    bool
	MakeUser    bool
	// FollowTo, with Follow, is where the view moved it short of the file's new path: its row follows behind there
	// (the maintainer's remedy, 2026-12-04, "follow", flaws 36 and 37).
	FollowTo string
	// Pending: it stays where it is, and says so. Clear: it sits where the file now is. ClearedFrom says that its
	// row said so of where it sits only now, as a rename back leaves it.
	Pending     string
	Clear       bool
	ClearedFrom string
	// Drop: its row goes, with the events that says.
	Drop bool
	// CountGone writes a copy-gone event, which the guard counts.
	CountGone   bool
	GoneNS      int64
	NothingLeft bool
	// KeepGone keeps a gone row under a guard, with where it was.
	KeepGone string
	// Trash queues a trash job, with Src the disk the copy went from: the row's own, when it says one.
	Trash bool
	Src   string
}

// OwnFile moves copies of a file to a new file row at a path: what is at the old path did not exist when
// the file left, or what moved to another target is a file of its own there, with the hash and chunks.
type OwnFile struct {
	Path     string
	Disks    []string
	WithHash bool
	Size     int64
	MtimeNS  int64
	First    int64
	// FollowRows are the rows that follow as a Follow does, for a copy that moved there.
	Follow []RowChange
	// Rival says that its copies join the file at that name, another rival's made in this step or one that holds it,
	// rather than go: one file that holds their versions, in conflict unless they held one hash (specs.md §15.12, Rivals;
	// flaws 98 and 99).
	Rival bool
}

// FileChange is what a decision does to one file.
type FileChange struct {
	ID            int64
	Path          string
	NewPath       string // empty when it keeps its path
	Rows          []RowChange
	Own           []OwnFile
	DropHash      bool
	ClearConflict bool
	Src           string // of a trash job
	Reason        string // of a trash job
	ThroughView   bool   // of a trash job: its deletion was made through Atoll's own view
	DropJobs      bool   // queued trash jobs go: a rename means that the deletion no longer stands
	DropFile      bool   // no copy is left
	Kept          bool   // a copy-kept event: a file a deletion did not reach
	KeptDisk      string
}

// ApplyDecisions writes the decisions of one page in one transaction, with what the pass said before
// anything runs on a disk (specs.md §15.12). Rows that hold each other's target pass through a value
// holding a NUL byte, which no path can, so it never outlives the transaction. A file that goes, no copy of it left, and
// keeps its name goes first: another file of the page may take that name (the random test of the passes, seed 83283).
func ApplyDecisions(ctx context.Context, db *sql.DB, nowNS int64, list []FileChange) error {
	goesFirst := func(c *FileChange) bool { return c.DropFile && c.NewPath == "" }
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		for i := range list {
			if c := &list[i]; goesFirst(c) {
				if err := applyFile(ctx, tx, nowNS, c); err != nil {
					return fmt.Errorf("file %q: %w", c.Path, err)
				}
			}
		}
		for i := range list {
			if c := &list[i]; c.NewPath != "" {
				if _, err := tx.ExecContext(ctx, "UPDATE files SET lpath = ? WHERE id = ?", []byte(fmt.Sprintf("\x00%d", c.ID)), c.ID); err != nil {
					return fmt.Errorf("file %q: %w", c.Path, err)
				}
			}
		}
		for i := range list {
			if c := &list[i]; c.NewPath != "" {
				if _, err := tx.ExecContext(ctx, "UPDATE files SET lpath = ?, lpath_key = ?, updated_ns = ? WHERE id = ?", []byte(c.NewPath), keyOf(c.NewPath), nowNS, c.ID); err != nil {
					return fmt.Errorf("file %q: %w", c.Path, err)
				}
			}
		}
		for i := range list {
			if c := &list[i]; !goesFirst(c) {
				if err := applyFile(ctx, tx, nowNS, c); err != nil {
					return fmt.Errorf("file %q: %w", c.Path, err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("decisions: %w", err)
	}
	return nil
}

func applyFile(ctx context.Context, tx *sql.Tx, nowNS int64, c *FileChange) error {
	for i := range c.Rows {
		if err := applyRow(ctx, tx, nowNS, c, &c.Rows[i]); err != nil {
			return fmt.Errorf("copy on %q: %w", c.Rows[i].Disk, err)
		}
	}
	for i := range c.Own {
		if err := applyOwn(ctx, tx, nowNS, c, &c.Own[i]); err != nil {
			return err
		}
	}
	if c.DropJobs {
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND state = ?", c.ID, JobQueued); err != nil {
			return fmt.Errorf("jobs: %w", err)
		}
	}
	if c.DropHash {
		if _, err := tx.ExecContext(ctx, "UPDATE files SET blake3 = NULL, updated_ns = ? WHERE id = ?", nowNS, c.ID); err != nil {
			return fmt.Errorf("hash: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM file_chunks WHERE file_id = ?", c.ID); err != nil {
			return fmt.Errorf("chunks: %w", err)
		}
		// What they were verified against is gone, and no later hash says anything of them (specs.md §15.5).
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET verified_ns = NULL, moved_ctime_ns = NULL WHERE file_id = ?", c.ID); err != nil {
			return fmt.Errorf("copies: %w", err)
		}
	}
	if c.ClearConflict {
		// What comes next gives it its state, as a file in conflict keeps that one otherwise; a corrupt file lets go of
		// the conflict it holds, and stays corrupt (specs.md §4).
		res, err := tx.ExecContext(ctx, `UPDATE files SET state = CASE state WHEN 'conflict' THEN 'pending' ELSE state END, conflict_held = 0, updated_ns = ?
			WHERE id = ? AND (state = 'conflict' OR conflict_held)`, nowNS, c.ID)
		if err != nil {
			return fmt.Errorf("state: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("state: %w", err)
		} else if n != 0 {
			if err := keepStaleLeft(ctx, tx, c.ID); err != nil {
				return err
			}
		}
	}
	if c.Kept {
		data := eventRow{Disk: c.KeptDisk}
		data.setPath(c.Path)
		if err := insertEvent(ctx, tx, nowNS, "warning", EventCopyKept, &data); err != nil {
			return err
		}
	}
	if c.DropFile {
		if err := dropFileIfEmpty(ctx, tx, c.ID); err != nil {
			return err
		}
	}
	return nil
}

// keepStaleLeft makes the stale copies of a file whose conflict ends in sync, its queued moves to the trash gone, when no
// other version of it is left: they are its version from then on, as the one atoll conflicts resolve keeps (specs.md
// §15.7, §15.12; flaw 126 of conformance/models/README.md, the maintainer's remedy of 2026-12-19). Left stale, the file's
// only copies, nothing presented them and nothing copied the file again.
func keepStaleLeft(ctx context.Context, tx *sql.Tx, fileID int64) error {
	res, err := tx.ExecContext(ctx, `UPDATE copies SET state = 'ok' WHERE file_id = ?1 AND state = 'stale'
		AND NOT EXISTS(SELECT 1 FROM copies WHERE file_id = ?1 AND state NOT IN ('stale', 'pending'))`, fileID)
	if err != nil {
		return fmt.Errorf("copies: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err //nolint:wrapcheck // nil when none was left stale alone
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND state = ?", fileID, JobQueued); err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	return nil
}

func applyRow(ctx context.Context, tx *sql.Tx, nowNS int64, c *FileChange, r *RowChange) error {
	if r.CountGone {
		data := eventRow{Disk: r.Disk, GoneNS: &r.GoneNS, NothingLeft: r.NothingLeft, File: c.ID}
		data.setPath(c.Path)
		if err := insertEvent(ctx, tx, nowNS, "info", EventCopyGone, &data); err != nil {
			return err
		}
	}
	switch {
	case r.Drop:
		if _, err := tx.ExecContext(ctx, "DELETE FROM copies WHERE file_id = ? AND disk_id = ?", c.ID, r.Disk); err != nil {
			return fmt.Errorf("drop: %w", err)
		}
	case r.Follow:
		return followRow(ctx, tx, c.ID, r)
	case r.Clear:
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET old_lpath = NULL, old_lpath_key = NULL WHERE file_id = ? AND disk_id = ?", c.ID, r.Disk); err != nil {
			return fmt.Errorf("clear: %w", err)
		}
		if r.ClearedFrom != "" {
			return dropJobsAbove(ctx, tx, r.Disk, r.ClearedFrom)
		}
	case r.Pending != "":
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET old_lpath = ?, old_lpath_key = ? WHERE file_id = ? AND disk_id = ?", []byte(r.Pending), keyOf(r.Pending), c.ID, r.Disk); err != nil {
			return fmt.Errorf("pending: %w", err)
		}
	case r.KeepGone != "":
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET old_lpath = ?, old_lpath_key = ? WHERE file_id = ? AND disk_id = ?", []byte(r.KeepGone), keyOf(r.KeepGone), c.ID, r.Disk); err != nil {
			return fmt.Errorf("keep: %w", err)
		}
	case r.Trash:
		// A copy deleted has nothing left to be refreshed from: its overwrite gives way to the deletion (specs.md §15.4).
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ? AND state = ? AND reason = ?",
			c.ID, r.Disk, JobQueued, ReasonOverwritten); err != nil {
			return fmt.Errorf("job: %w", err)
		}
		// A file decided again with a job still queued: that job stands, with what it was asked for.
		src := c.Src
		if r.Src != "" {
			src = r.Src
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) SELECT 'trash', ?1, ?2, ?3, ?4, ?5
			WHERE NOT EXISTS(SELECT 1 FROM jobs WHERE kind = 'trash' AND file_id = ?1 AND dst_disk = ?3 AND state = ?4 AND reason = ?5)`,
			c.ID, src, r.Disk, JobQueued, c.Reason)
		if err != nil {
			return fmt.Errorf("job: %w", err)
		}
		if c.ThroughView {
			// One queued before for a deletion made directly says so too from now on.
			if _, err := tx.ExecContext(ctx, "UPDATE jobs SET payload = ? WHERE kind = 'trash' AND file_id = ? AND dst_disk = ? AND state = ? AND reason = ?",
				throughViewPayload, c.ID, r.Disk, JobQueued, c.Reason); err != nil {
				return fmt.Errorf("job: %w", err)
			}
		}
	}
	return nil
}

// dropJobsAbove ends the folder jobs of a disk above a place: a copy there is back where the user wants it, and a
// job would carry it away again. What is left below follows one by one (specs.md §15.12).
func dropJobsAbove(ctx context.Context, tx *sql.Tx, disk, place string) error {
	jobs, err := queryAll(ctx, tx, scanFolderJob, folderJobsOfSQL, disk)
	if err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	for _, j := range jobs {
		if !strings.HasPrefix(place, j.From+"/") {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE id = ?", j.ID); err != nil {
			return fmt.Errorf("job: %w", err)
		}
	}
	return nil
}

func followRow(ctx context.Context, tx *sql.Tx, fileID int64, r *RowChange) error {
	var behind, behindKey any
	if r.FollowTo != "" {
		behind, behindKey = []byte(r.FollowTo), keyOf(r.FollowTo)
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE copies SET old_lpath = ?7, old_lpath_key = ?8, gone_ns = NULL, gone_kind = NULL, nlink = ?1,
			ctime_ns = CASE WHEN ?2 IS NULL THEN ctime_ns ELSE ?2 END,
			verified_ns = CASE WHEN ?3 THEN NULL ELSE verified_ns END,
			moved_ctime_ns = CASE WHEN ?2 IS NULL THEN moved_ctime_ns WHEN (?3 AND verified_ns IS NOT NULL) OR moved_ctime_ns = ctime_ns THEN ?2 END,
			first_seen_ns = CASE WHEN ?4 AND created_by = 'atoll' AND state IN ('ok', 'surplus') AND (verified_ns IS NOT NULL OR moved_ctime_ns = ctime_ns)
				THEN (SELECT min(o.first_seen_ns) FROM copies o WHERE o.file_id = ?5 AND o.state IN ('ok', 'surplus')) ELSE first_seen_ns END,
			created_by = CASE WHEN ?4 THEN 'user' ELSE created_by END
		WHERE file_id = ?5 AND disk_id = ?6`,
		r.FollowNlink, r.FollowCtime, r.Unverify, r.MakeUser, fileID, r.Disk, behind, behindKey)
	if err != nil {
		return fmt.Errorf("follow: %w", err)
	}
	return nil
}

func FollowCopy(ctx context.Context, db *sql.DB, fileID int64, r *RowChange) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := followRow(ctx, tx, fileID, r); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func applyOwn(ctx context.Context, tx *sql.Tx, nowNS int64, c *FileChange, o *OwnFile) error {
	var id int64
	// Another file of this step may have taken that path. Its row goes, and the next walk says what that
	// copy is, as it does of any file found there, with the checks of a copy not yet in the catalog.
	err := tx.QueryRowContext(ctx, "SELECT id FROM files WHERE lpath = ?", []byte(o.Path)).Scan(&id)
	switch {
	case err == nil && o.Rival:
		return joinRival(ctx, tx, nowNS, c, o, id)
	case err == nil:
		for _, disk := range o.Disks {
			if _, err := tx.ExecContext(ctx, "DELETE FROM copies WHERE file_id = ? AND disk_id = ?", c.ID, disk); err != nil {
				return fmt.Errorf("copy on %q: %w", disk, err)
			}
		}
		return nil
	case isNoRows(err):
		err := tx.QueryRowContext(ctx, `
			INSERT INTO files(lpath, lpath_key, size, mtime_ns, blake3, replicas_target, mode, state, first_seen_ns, updated_ns)
			SELECT ?1, ?2, ?3, ?4, CASE WHEN ?5 THEN blake3 ELSE NULL END, 0, 'deferred', 'pending', ?6, ?7 FROM files WHERE id = ?8
			RETURNING id`,
			[]byte(o.Path), keyOf(o.Path), o.Size, o.MtimeNS, o.WithHash, o.First, nowNS, c.ID).Scan(&id)
		if err != nil {
			return fmt.Errorf("file %q: %w", o.Path, err)
		}
		if o.WithHash {
			if _, err := tx.ExecContext(ctx, "INSERT INTO file_chunks(file_id, chunks) SELECT ?, chunks FROM file_chunks WHERE file_id = ?", id, c.ID); err != nil {
				return fmt.Errorf("chunks: %w", err)
			}
		}
	case err != nil:
		return fmt.Errorf("file %q: %w", o.Path, err)
	}
	for _, disk := range o.Disks {
		// With no hash to its file, it has nothing it was verified against.
		if _, err := tx.ExecContext(ctx, `UPDATE copies SET file_id = ?1, verified_ns = CASE WHEN ?2 THEN verified_ns ELSE NULL END,
			moved_ctime_ns = CASE WHEN ?2 THEN moved_ctime_ns ELSE NULL END,
			verify_began_ns = CASE WHEN ?2 THEN verify_began_ns ELSE NULL END WHERE file_id = ?3 AND disk_id = ?4`, id, o.WithHash, c.ID, disk); err != nil {
			return fmt.Errorf("copy on %q: %w", disk, err)
		}
	}
	for i := range o.Follow {
		if err := followRow(ctx, tx, id, &o.Follow[i]); err != nil {
			return err
		}
	}
	return nil
}

// joinRival puts the copies of a rival that moved to a name into the file there: the one another rival made in this
// step, no file holding that name when the pass decided (flaw 98), or the one holding it, with no copy on those disks
// once its copies behind there went (flaw 99). One file holds their versions, in conflict unless both held one hash,
// each copy read against another version's hash no longer verified, as a modification's conflict leaves them (specs.md
// §15.12, Rivals). A rival in conflict holds versions of its own, whatever its row's hash: the file is in conflict
// then, and so it stays where it was (flaw 157).
func joinRival(ctx context.Context, tx *sql.Tx, nowNS int64, c *FileChange, o *OwnFile, id int64) error {
	var same bool
	err := tx.QueryRowContext(ctx, `SELECT coalesce(a.blake3 IS NOT NULL AND a.blake3 = b.blake3 AND b.state <> 'conflict', 0)
		FROM files a, files b WHERE a.id = ? AND b.id = ?`, id, c.ID).Scan(&same)
	if err != nil {
		return fmt.Errorf("file %q: %w", o.Path, err)
	}
	for _, disk := range o.Disks {
		// A file holding the name with a copy pending there, its job queued, lets go of both: the copy that joins it is
		// there already (flaw 99). One whose job runs holds the file's decisions, which wait.
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'replicate' AND file_id = ? AND dst_disk = ? AND state = ?", id, disk, JobQueued); err != nil {
			return fmt.Errorf("jobs: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM copies AS c WHERE c.file_id = ? AND c.disk_id = ? AND c.state = 'pending' AND NOT "+jobThere, id, disk); err != nil {
			return fmt.Errorf("pending copy: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE copies SET file_id = ?1, verified_ns = CASE WHEN ?2 THEN verified_ns ELSE NULL END,
			moved_ctime_ns = CASE WHEN ?2 THEN moved_ctime_ns ELSE NULL END,
			verify_began_ns = CASE WHEN ?2 THEN verify_began_ns ELSE NULL END WHERE file_id = ?3 AND disk_id = ?4`, id, same, c.ID, disk); err != nil {
			return fmt.Errorf("copy on %q: %w", disk, err)
		}
	}
	for i := range o.Follow {
		if err := followRow(ctx, tx, id, &o.Follow[i]); err != nil {
			return err
		}
	}
	if same {
		return nil
	}
	if _, err := tx.ExecContext(ctx, setConflictSQL, nowNS, id); err != nil {
		return fmt.Errorf("file %q: %w", o.Path, err)
	}
	return nil
}

// queryAll gives what scan makes of each row of a query, and closes them before anything else runs on
// the transaction.
func queryAll[T any](ctx context.Context, tx *sql.Tx, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	return out, nil
}

func scanBytes(rows *sql.Rows) (string, error) {
	var p []byte
	if err := rows.Scan(&p); err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	return string(p), nil
}

func scanFolderJob(rows *sql.Rows) (FolderJob, error) {
	var j FolderJob
	var payload string
	if err := rows.Scan(&j.ID, &payload); err != nil {
		return j, fmt.Errorf("read: %w", err)
	}
	var err error
	j.From, j.To, err = decodeFolderPayload(payload)
	return j, err
}

const otherFolderSQL = `SELECT 1 FROM entries WHERE disk_id = ? AND lpath = ? AND kind = 'dir'
	AND (file_key <> ? OR btime_ns <> ?)`

func dropJobsOfOthers(ctx context.Context, tx *sql.Tx, disk string, entries []EntryRow) error {
	jobs, err := queryAll(ctx, tx, scanFolderJob, folderJobsOfSQL, disk)
	if err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	if len(jobs) == 0 {
		return nil
	}
	seen := make(map[string]*EntryRow, len(entries))
	for i := range entries {
		seen[entries[i].Path] = &entries[i]
	}
	for _, j := range jobs {
		e := seen[j.From]
		if e == nil {
			continue
		}
		var other int
		err := tx.QueryRowContext(ctx, otherFolderSQL, disk, []byte(j.From), e.FileKey, e.BtimeNS).Scan(&other)
		if isNoRows(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("entry %q: %w", j.From, err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE id = ?", j.ID); err != nil {
			return fmt.Errorf("job: %w", err)
		}
	}
	return nil
}

// FilesBelow gives the files at or below a folder, with their copies, a page at a time.
func FilesBelow(ctx context.Context, r *FileReader, folder string) ([]FileRow, error) {
	if len(r.after) == 0 {
		r.after = []byte(folder + "/")
	}
	list, err := r.page(ctx, "SELECT * FROM files WHERE lpath > ? ORDER BY lpath LIMIT ?")
	if err != nil {
		return nil, err
	}
	for i := range list {
		if !strings.HasPrefix(list[i].Path, folder+"/") {
			return list[:i], nil
		}
	}
	return list, nil
}

// EntryIdentity is what a folder's row says of it.
type EntryIdentity struct {
	Path    string
	FileKey sql.NullString
	BtimeNS sql.NullInt64
}

// IgnoredPaths gives the names a disk holds as ignored entries: logical files of no one's, and no place a
// copy can have gone to.
func IgnoredPaths(ctx context.Context, db *sql.DB, disk string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT lpath FROM entries WHERE disk_id = ? AND kind = 'ignored'", disk)
	if err != nil {
		return nil, fmt.Errorf("entries of %q: %w", disk, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var p []byte
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("entries of %q: %w", disk, err)
		}
		out[string(p)] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("entries of %q: %w", disk, err)
	}
	return out, nil
}

// EachFolderRow gives the folder rows of a disk.
func EachFolderRow(ctx context.Context, db *sql.DB, disk string, fn func(*EntryIdentity)) error {
	rows, err := db.QueryContext(ctx, "SELECT lpath, file_key, btime_ns FROM entries WHERE disk_id = ? AND kind = 'dir' ORDER BY lpath", disk)
	if err != nil {
		return fmt.Errorf("folders of %q: %w", disk, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p []byte
		var e EntryIdentity
		if err := rows.Scan(&p, &e.FileKey, &e.BtimeNS); err != nil {
			return fmt.Errorf("folders of %q: %w", disk, err)
		}
		e.Path = string(p)
		fn(&e)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("folders of %q: %w", disk, err)
	}
	return nil
}

// EachEntryBelow gives the paths of the entries of a disk below a folder.
func EntriesBelow(ctx context.Context, db *sql.DB, disk, folder string) ([]string, error) {
	lo, hi := folderRange(folder)
	rows, err := db.QueryContext(ctx, "SELECT lpath FROM entries WHERE disk_id = ? AND lpath >= ? AND lpath < ? ORDER BY lpath", disk, lo, hi)
	if err != nil {
		return nil, fmt.Errorf("entries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []string
	for rows.Next() {
		var p []byte
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("entries: %w", err)
		}
		list = append(list, string(p))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("entries: %w", err)
	}
	return list, nil
}

// What reads below a folder: ?1 the disk and ?2, ?3 the bounds of folderRange, unless said otherwise. Each reads the files
// by the range of their paths, then each copy by its key, or the copies of a disk by their old path. Led by the disk,
// as SQLite chooses with no statistics, it read every copy of that disk, and a pass asks once for each folder a disk
// lost: about 800 folders and 200,000 copies took two minutes (specs.md §26). CROSS JOIN keeps the files first.
const (
	copiesBelowSQL = `
		SELECT (SELECT count(*) FROM files f CROSS JOIN copies c ON c.file_id = f.id WHERE c.disk_id = ?1 AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3)
			+ (SELECT count(*) FROM copies WHERE disk_id = ?1 AND old_lpath >= ?2 AND old_lpath < ?3)`
	// A copy yet to make is not there, and has no old path.
	madeBelowSQL = `
		SELECT (SELECT count(*) FROM files f CROSS JOIN copies c ON c.file_id = f.id WHERE c.disk_id = ?1 AND c.state <> 'pending' AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3)
			+ (SELECT count(*) FROM copies WHERE disk_id = ?1 AND old_lpath >= ?2 AND old_lpath < ?3)`
	// The copies of a disk below a folder whose clock runs, those yet to make left out: copies_gone holds them.
	clockedBelowSQL = `
		SELECT c.file_id, c.gone_ns, c.gone_kind FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ?1 AND c.gone_ns IS NOT NULL AND c.state <> 'pending'
			AND ((c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3) OR (c.old_lpath >= ?2 AND c.old_lpath < ?3))
		ORDER BY c.file_id`
	settledBelowSQL = `
		SELECT (SELECT count(*) FROM files f CROSS JOIN copies c ON c.file_id = f.id WHERE c.disk_id = ?1 AND c.gone_ns IS NULL AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3)
			+ (SELECT count(*) FROM copies WHERE disk_id = ?1 AND gone_ns IS NULL AND old_lpath >= ?2 AND old_lpath < ?3)`
	atOwnPathBelowSQL = `
		SELECT f.lpath FROM files f CROSS JOIN copies c ON c.file_id = f.id
		WHERE c.disk_id = ?1 AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3 ORDER BY f.lpath`
	// ?1, ?2 the bounds, and ?3 the disk left out.
	disksBelowSQL = `
		SELECT c.disk_id AS d FROM copies c JOIN files f ON f.id = c.file_id WHERE c.old_lpath IS NULL AND f.lpath >= ?1 AND f.lpath < ?2 AND c.disk_id <> ?3
		UNION SELECT id FROM disks WHERE id <> ?3 AND EXISTS(SELECT 1 FROM copies o WHERE o.disk_id = disks.id AND o.old_lpath >= ?1 AND o.old_lpath < ?2)
		UNION SELECT disk_id FROM entries WHERE lpath >= ?1 AND lpath < ?2 AND disk_id <> ?3
		ORDER BY d`
	// ?4 for a reprise.
	folderRowsSQL = `
		SELECT c.file_id, c.old_lpath, f.lpath FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ?1 AND (c.gone_ns IS NULL OR (?4 AND c.gone_kind = 'moved')) AND c.old_lpath >= ?2 AND c.old_lpath < ?3
		UNION ALL
		SELECT c.file_id, f.lpath, f.lpath FROM files f CROSS JOIN copies c ON c.file_id = f.id
		WHERE ?4 AND c.disk_id = ?1 AND (c.gone_ns IS NULL OR c.gone_kind = 'moved') AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3
			AND EXISTS(SELECT 1 FROM copies o WHERE o.file_id = c.file_id AND o.disk_id <> c.disk_id AND o.old_lpath IS NULL)
		UNION
		SELECT c.file_id, f.lpath, f.lpath FROM jobs j JOIN files f ON f.id = j.file_id JOIN copies c ON c.file_id = j.file_id AND c.disk_id = j.dst_disk
		WHERE j.kind = 'trash' AND j.dst_disk = ?1 AND j.reason = 'deleted' AND (c.gone_ns IS NULL OR (?4 AND c.gone_kind = 'moved'))
			AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3
		UNION
		SELECT c.file_id, f.lpath, f.lpath FROM files f CROSS JOIN copies c ON c.file_id = f.id
		WHERE c.disk_id = ?1 AND c.gone_ns IS NULL AND c.old_lpath IS NULL AND f.lpath >= ?2 AND f.lpath < ?3
			AND EXISTS(SELECT 1 FROM copies o WHERE o.file_id = c.file_id AND o.disk_id <> c.disk_id AND o.old_lpath IS NULL AND o.gone_kind = 'moved')`
)

// rewriteEntries gives the entries of a disk at or below a folder the new folder's path, as what a
// rename does to them.
func rewriteEntries(ctx context.Context, tx *sql.Tx, disk, from, to string) error {
	lo, hi := folderRange(from)
	paths, err := queryAll(ctx, tx, scanBytes, "SELECT lpath FROM entries WHERE disk_id = ?1 AND (lpath = ?2 OR lpath >= ?3 AND lpath < ?4) ORDER BY lpath", disk, []byte(from), lo, hi)
	if err != nil {
		return fmt.Errorf("entries: %w", err)
	}
	for _, p := range paths {
		next := to + strings.TrimPrefix(p, from)
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO entries(lpath, lpath_key, disk_id, kind, mode, mtime_ns, target, created_by, file_key, btime_ns, size, uid, gid)
			SELECT ?, ?, disk_id, kind, mode, mtime_ns, target, created_by, file_key, btime_ns, size, uid, gid FROM entries WHERE disk_id = ? AND lpath = ?`,
			[]byte(next), keyOf(next), disk, []byte(p))
		if err != nil {
			return fmt.Errorf("entry %q: %w", p, err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM entries WHERE disk_id = ? AND lpath = ?", disk, []byte(p)); err != nil {
			return fmt.Errorf("entry %q: %w", p, err)
		}
	}
	return nil
}

// CopiesBelow counts the copies of a disk that sit below a folder.
func CopiesBelow(ctx context.Context, db *sql.DB, disk, folder string) (int64, error) {
	lo, hi := folderRange(folder)
	var count int64
	err := db.QueryRowContext(ctx, copiesBelowSQL, disk, lo, hi).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("copies: %w", err)
	}
	return count, nil
}

// MadeBelow counts the copies of a disk that sit below a folder, leaving out those yet to make: a pending copy holds
// its place in the catalog and is nowhere on the disk (specs.md §14.1). A folder renamed on that disk waits for the
// copies below its old name to leave it, and one that was never there never leaves (specs.md §15.12).
func MadeBelow(ctx context.Context, db *sql.DB, disk, folder string) (int64, error) {
	lo, hi := folderRange(folder)
	var count int64
	err := db.QueryRowContext(ctx, madeBelowSQL, disk, lo, hi).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("copies: %w", err)
	}
	return count, nil
}

// ClockedCopy is a copy whose clock runs: its file, and since when and as what it went (gone_ns, gone_kind).
type ClockedCopy struct {
	FileID   int64
	GoneNS   int64
	GoneKind sql.NullString
}

// EachClockedBelow gives, one at a time, each copy of a disk that sits below a folder with a clock running, leaving out
// those yet to make, until fn says to stop. A folder renamed on that disk may wait for one of them (specs.md §15.12).
func EachClockedBelow(ctx context.Context, db *sql.DB, disk, folder string, fn func(*ClockedCopy) bool) error {
	lo, hi := folderRange(folder)
	rows, err := db.QueryContext(ctx, clockedBelowSQL, disk, lo, hi)
	if err != nil {
		return fmt.Errorf("copies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k ClockedCopy
		if err := rows.Scan(&k.FileID, &k.GoneNS, &k.GoneKind); err != nil {
			return fmt.Errorf("copies: %w", err)
		}
		if !fn(&k) {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("copies: %w", err)
	}
	return nil
}

// SettledBelow counts the copies of a disk that sit below a folder with no clock running: none of these
// went at the last look. A pass goes by this to say that a copy moved with a folder (specs.md §15.12).
func SettledBelow(ctx context.Context, db *sql.DB, disk, folder string) (int64, error) {
	lo, hi := folderRange(folder)
	var count int64
	err := db.QueryRowContext(ctx, settledBelowSQL, disk, lo, hi).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("copies: %w", err)
	}
	return count, nil
}

// AtOwnPathBelow gives the paths of the copies of a disk that sit at their file's path, below a folder.
func AtOwnPathBelow(ctx context.Context, db *sql.DB, disk, folder string) ([]string, error) {
	lo, hi := folderRange(folder)
	rows, err := db.QueryContext(ctx, atOwnPathBelowSQL, disk, lo, hi)
	if err != nil {
		return nil, fmt.Errorf("copies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []string
	for rows.Next() {
		var p []byte
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("copies: %w", err)
		}
		list = append(list, string(p))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("copies: %w", err)
	}
	return list, nil
}

// PathHeld says whether a file row holds a path.
func PathHeld(ctx context.Context, db *sql.DB, path string) (bool, error) {
	var held bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM files WHERE lpath = ?)", []byte(path)).Scan(&held); err != nil {
		return false, fmt.Errorf("files: %w", err)
	}
	return held, nil
}

// folderRange gives the bounds of what sits below a folder: / is followed by 0 in byte order.
func folderRange(folder string) (lo, hi []byte) {
	return []byte(folder + "/"), []byte(folder + "0")
}

// DisksBelow gives the disks that hold a copy or an entry below a folder, but for one, as the catalog or a transaction
// of it says.
func DisksBelow(ctx context.Context, db rowsQuerier, folder, except string) ([]string, error) {
	lo, hi := folderRange(folder)
	rows, err := db.QueryContext(ctx, disksBelowSQL, lo, hi, except)
	if err != nil {
		return nil, fmt.Errorf("disks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("disks: %w", err)
		}
		list = append(list, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("disks: %w", err)
	}
	return list, nil
}

// CatchUp says that a copy reached its file's path by itself: only the row follows.
func CatchUp(ctx context.Context, db *sql.DB, disk string, fileID int64, done *RenameDone) error {
	_, err := db.ExecContext(ctx, `
		UPDATE copies SET old_lpath = NULL, old_lpath_key = NULL, gone_ns = NULL, gone_kind = NULL, nlink = ?1, ctime_ns = COALESCE(?2, ctime_ns), verified_ns = NULL,
			moved_ctime_ns = CASE WHEN ?2 IS NULL THEN moved_ctime_ns WHEN verified_ns IS NOT NULL OR moved_ctime_ns = ctime_ns THEN ?2 END
		WHERE file_id = ?3 AND disk_id = ?4`, done.Nlink, done.Ctime, fileID, disk)
	if err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	return nil
}

// setConflictSQL says that the copies of file ?2 differ, every version kept. A file corrupt stays so, as it shows
// corrupt first, and holds the conflict, which is its state once no copy of it is corrupt (specs.md §4, §16).
const setConflictSQL = `UPDATE files SET state = CASE state WHEN 'corrupt' THEN state ELSE 'conflict' END,
	conflict_held = (state = 'corrupt'), updated_ns = ?1 WHERE id = ?2`

// SetConflict says that the copies of a file differ, every version kept.
func SetConflict(ctx context.Context, db *sql.DB, fileID, nowNS int64) error {
	if _, err := db.ExecContext(ctx, setConflictSQL, nowNS, fileID); err != nil {
		return fmt.Errorf("file %d: %w", fileID, err)
	}
	return nil
}

// JobDisks gives the disks with a queued trash job for a file.
func JobDisks(ctx context.Context, db *sql.DB, fileID int64) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT dst_disk FROM jobs WHERE kind = 'trash' AND file_id = ? AND state = ? ORDER BY dst_disk", fileID, JobQueued)
	if err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("jobs: %w", err)
		}
		list = append(list, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	return list, nil
}

// FolderRow says a folder renamed on the disk that holds it: its entries follow, and the other disks get
// a job, or an earlier job moves on (specs.md §15.12).
func FolderRow(ctx context.Context, db *sql.DB, disk, from, to string, others []string) error {
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		if err := rewriteEntries(ctx, tx, disk, from, to); err != nil {
			return err
		}
		if err := moveFolderJobs(ctx, tx, from, to); err != nil {
			return err
		}
		for _, other := range others {
			if err := queueFolderJob(ctx, tx, disk, other, from, to); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("folder %q: %w", from, err)
	}
	return nil
}

// FolderJob is a folder to rename on a disk.
type FolderJob struct {
	ID       int64
	Src, Dst string
	From, To string
	// Chain says that it is a pass's rename for a disk that missed a folder's rename of the view and the later renames
	// that carried it on, never queued (jobs.backRenames; ViewHold.Chain).
	Chain bool
	// Past says that it is a pass's rename for a disk that made a folder's rename of the view, from the end of its
	// chain to where a user renamed that folder directly on another disk, never queued (jobs.pastRenames;
	// ViewHold.Past). Key is then the inode of the folder it takes, in decimal: the one that rename keyed for its disk,
	// and At the time that rename was journaled, in Unix nanoseconds UTC.
	Past bool
	Key  string
	At   int64
}

// EntryKeyAt gives the inode a disk's entry at a path records, as its last walk found it: "" when there is no entry, or
// one that records none.
func EntryKeyAt(ctx context.Context, db *sql.DB, disk, path string) (string, error) {
	var key sql.NullString
	err := db.QueryRowContext(ctx, "SELECT file_key FROM entries WHERE lpath = ? AND disk_id = ?", []byte(path), disk).Scan(&key)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("entry %q: %w", path, err)
	}
	return key.String, nil
}

// EntryFolderAt is EntryKeyAt with the creation time the entry records, in Unix nanoseconds UTC, and whether it records
// one: a folder found at that name with the inode it records, born after that time, is another, as a filesystem hands a
// freed inode out again (the maintainer's remedy of 2026-12-06, "born-after" everywhere).
func EntryFolderAt(ctx context.Context, db *sql.DB, disk, path string) (string, int64, bool, error) {
	var key sql.NullString
	var born sql.NullInt64
	err := db.QueryRowContext(ctx, "SELECT file_key, btime_ns FROM entries WHERE lpath = ? AND disk_id = ?", []byte(path), disk).Scan(&key, &born)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", 0, false, nil
	case err != nil:
		return "", 0, false, fmt.Errorf("entry %q: %w", path, err)
	}
	return key.String, born.Int64, born.Valid, nil
}

// The reads of the folder jobs: those of a disk, whatever their state, those of every disk, the job a rename on
// two disks would queue twice, and those of a disk still to run, by id.
const (
	folderJobsOfSQL   = "SELECT id, payload FROM jobs WHERE kind = 'rename' AND dst_disk = ?"
	allFolderJobsSQL  = "SELECT id, payload FROM jobs WHERE kind = 'rename'"
	queueFolderJobSQL = `
		INSERT INTO jobs(kind, src_disk, dst_disk, payload, state) SELECT 'rename', ?1, ?2, ?3, ?4
		WHERE NOT EXISTS(SELECT 1 FROM jobs WHERE kind = 'rename' AND dst_disk = ?2 AND payload = ?3 AND state = ?4)`
	folderJobsSQL = "SELECT id, src_disk, dst_disk, payload FROM jobs WHERE kind = 'rename' AND dst_disk = ? AND state = ? ORDER BY id"
)

type folderPayload struct {
	From string `json:"from_b64"`
	To   string `json:"to_b64"`
}

func encodeFolderPayload(from, to string) (string, error) {
	text, err := json.Marshal(folderPayload{
		From: base64.StdEncoding.EncodeToString([]byte(from)),
		To:   base64.StdEncoding.EncodeToString([]byte(to)),
	})
	if err != nil {
		return "", fmt.Errorf("payload: %w", err)
	}
	return string(text), nil
}

func decodeFolderPayload(text string) (from, to string, err error) {
	var p folderPayload
	if err := json.Unmarshal([]byte(text), &p); err != nil {
		return "", "", fmt.Errorf("payload: %w", err)
	}
	a, err := base64.StdEncoding.DecodeString(p.From)
	if err != nil {
		return "", "", fmt.Errorf("payload: %w", err)
	}
	b, err := base64.StdEncoding.DecodeString(p.To)
	if err != nil {
		return "", "", fmt.Errorf("payload: %w", err)
	}
	return string(a), string(b), nil
}

func queueFolderJob(ctx context.Context, tx *sql.Tx, src, dst, from, to string) error {
	payload, err := encodeFolderPayload(from, to)
	if err != nil {
		return err
	}
	// One folder renamed on two disks: one operation for each other disk.
	_, err = tx.ExecContext(ctx, queueFolderJobSQL, src, dst, payload, JobQueued)
	if err != nil {
		return fmt.Errorf("job: %w", err)
	}
	return nil
}

// moveFolderJobs gives a further rename to the jobs whose target was that folder or below it, and drops
// one whose two paths become equal.
func moveFolderJobs(ctx context.Context, tx *sql.Tx, from, to string) error {
	jobs, err := queryAll(ctx, tx, scanFolderJob, allFolderJobsSQL)
	if err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	for _, j := range jobs {
		next, moved := FurtherRename(j.To, from, to)
		if !moved {
			continue
		}
		if next == j.From {
			if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE id = ?", j.ID); err != nil {
				return fmt.Errorf("job: %w", err)
			}
			continue
		}
		payload, err := encodeFolderPayload(j.From, next)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE jobs SET payload = ? WHERE id = ?", payload, j.ID); err != nil {
			return fmt.Errorf("job: %w", err)
		}
	}
	return nil
}

// FurtherRename says where a job's target goes when a folder is renamed from one name to another, and
// whether it is at or below that folder at all. A job whose paths then become equal goes.
func FurtherRename(target, from, to string) (string, bool) {
	if !pathAtOrBelow(target, from) {
		return "", false
	}
	return to + strings.TrimPrefix(target, from), true
}

// FolderJobs gives the folders to rename on a disk, by their old path.
func FolderJobs(ctx context.Context, db *sql.DB, disk string) ([]FolderJob, error) {
	rows, err := db.QueryContext(ctx, folderJobsSQL, disk, JobQueued)
	if err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []FolderJob
	for rows.Next() {
		var j FolderJob
		var payload string
		if err := rows.Scan(&j.ID, &j.Src, &j.Dst, &payload); err != nil {
			return nil, fmt.Errorf("jobs: %w", err)
		}
		if j.From, j.To, err = decodeFolderPayload(payload); err != nil {
			return nil, err
		}
		list = append(list, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	return list, nil
}

// DropJob removes a job that is over.
func DropJob(ctx context.Context, db *sql.DB, id int64) error {
	if _, err := db.ExecContext(ctx, "DELETE FROM jobs WHERE id = ?", id); err != nil {
		return fmt.Errorf("job %d: %w", id, err)
	}
	return nil
}

// RenameRow is a copy that has not followed its file's rename yet.
type RenameRow struct {
	FileID   int64
	Place    string
	Target   string
	Size     sql.NullInt64
	MtimeNS  sql.NullInt64
	CtimeNS  sql.NullInt64
	BtimeNS  sql.NullInt64
	FileKey  sql.NullString
	Verified sql.NullInt64
}

// ForgetCopyBehind takes out of the catalog the copy of a file on a disk that is behind its file's name at a place that
// holds no regular file, or another file's copy moved onto it, a copy the walk of that disk found nowhere else: nothing of it is on its disk. Nothing is
// deleted or decided of its file, which keeps its other copies, and the plan makes a replica again as its rules want;
// what stands at the place stays (specs.md §15.12; flaw 146 of conformance/models/README.md, the maintainer's remedy
// of 2026-12-20, "gone from the disk"). A copy no longer behind at that place stays as it is. It says whether the copy
// went.
func ForgetCopyBehind(ctx context.Context, db *sql.DB, fileID int64, disk, place string) (forgot bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	res, err := tx.ExecContext(ctx, "DELETE FROM copies WHERE file_id = ? AND disk_id = ? AND old_lpath = ?", fileID, disk, []byte(place))
	if err != nil {
		return false, fmt.Errorf("copy: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("copy: %w", err)
	}
	if n > 0 {
		if err := dropFileIfEmpty(ctx, tx, fileID); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return n > 0, nil
}

// PlaceCopyAt says that the copy of a file on a disk, behind its file's name at a place, sits at another, where a walk
// found it, the very inode: its rename goes from there (specs.md §15.12; flaw 161 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-22, "from where it is"). A copy no longer behind at that place, or of another inode,
// stays as it is. It says whether the copy's place changed.
func PlaceCopyAt(ctx context.Context, db *sql.DB, fileID int64, disk, place, found, fileKey string) (bool, error) {
	result, err := db.ExecContext(ctx, `UPDATE copies SET old_lpath = ?1, old_lpath_key = ?2
		WHERE file_id = ?3 AND disk_id = ?4 AND file_key = ?5 AND old_lpath = ?6`,
		[]byte(found), keyOf(found), fileID, disk, fileKey, []byte(place))
	if err != nil {
		return false, fmt.Errorf("copy: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("copy: %w", err)
	}
	return n > 0, nil
}

// AwaitedAt says whether a disk holds the copy of another file than fileID behind its file's name, which is the path: a
// copy that sits at that path holds that file's rename there (flaw 161 of conformance/models/README.md).
func AwaitedAt(ctx context.Context, db *sql.DB, disk, path string, fileID int64) (bool, error) {
	var awaited bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ?1 AND c.old_lpath IS NOT NULL AND f.lpath = ?2 AND c.file_id <> ?3)`,
		disk, []byte(path), fileID).Scan(&awaited)
	if err != nil {
		return false, fmt.Errorf("copies: %w", err)
	}
	return awaited, nil
}

// ForgetSourceReplaced takes out of the catalog the copy of a file on a disk that sits at a place that holds no regular
// file, the walk of that disk having found it nowhere else, when it was the only source a copy of its file could be made
// from: nothing of it is on its disk. Nothing is deleted or decided of its file, and what stands at the place stays
// (specs.md §14.2, §15.4; conformance/models/README.md, observation 36, the maintainer's remedy of 2026-12-21, "gone from
// the disk", as for flaw 146: ForgetCopyBehind). A copy no longer at that place stays as it is. It says whether the copy
// went.
func ForgetSourceReplaced(ctx context.Context, db *sql.DB, fileID int64, disk, place string) (forgot bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	res, err := tx.ExecContext(ctx, `DELETE FROM copies WHERE file_id = ?1 AND disk_id = ?2
		AND COALESCE(old_lpath, (SELECT lpath FROM files WHERE id = ?1)) = ?3`, fileID, disk, []byte(place))
	if err != nil {
		return false, fmt.Errorf("copy: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("copy: %w", err)
	}
	if n > 0 {
		if err := dropFileIfEmpty(ctx, tx, fileID); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return n > 0, nil
}

// PendingRenames gives the copies of a disk that have not followed a rename, by where they sit.
func PendingRenames(ctx context.Context, db *sql.DB, disk string, after string, limit int) ([]RenameRow, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT c.file_id, c.old_lpath, f.lpath, c.size, c.mtime_ns, c.ctime_ns, c.btime_ns, c.file_key, c.verified_ns
		FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ? AND c.old_lpath > ?
		ORDER BY c.old_lpath LIMIT ?`, disk, []byte(after), limit)
	if err != nil {
		return nil, fmt.Errorf("renames: %w", err)
	}
	defer func() { _ = rows.Close() }()
	list := []RenameRow{}
	for rows.Next() {
		var r RenameRow
		var place, target []byte
		if err := rows.Scan(&r.FileID, &place, &target, &r.Size, &r.MtimeNS, &r.CtimeNS, &r.BtimeNS, &r.FileKey, &r.Verified); err != nil {
			return nil, fmt.Errorf("renames: %w", err)
		}
		r.Place, r.Target = string(place), string(target)
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("renames: %w", err)
	}
	return list, nil
}

// BeginRename journals a rename on a disk, before anything is written to it.
func BeginRename(ctx context.Context, db *sql.DB, disk, path, target, fileKey string, nowNS int64) (*Op, error) {
	return BeginHeldRename(ctx, db, disk, path, target, fileKey, nowNS, nil)
}

// ViewHold is what a rename of a pass waits for of Atoll's own view (specs.md §15.12, §21.2; conformance/models/
// README.md, flaw 22, the maintainer's remedy, 2026-11-24): an operation of the view no pass has taken in, at, below or
// above either name, of an id at Since or past it, other than the same rename once done, which is what the pass
// carries out; under way, it holds as any other (flaw 40, the maintainer's remedy, 2026-12-04).
type ViewHold struct {
	Since int64
	// Chain says that the rename carries out, on a disk that missed them, a folder's rename of the view and the later
	// renames that carried it on: those do not hold it (viewHoldsRename; the maintainer's remedy of 2026-12-05, "wait
	// then follow").
	Chain bool
	// Past says that the rename carries on, on a disk that made them, a folder's rename of the view and the later
	// renames that carried it on, from the end of their chain, as a user renamed that folder directly from there on
	// another disk: those do not hold it (viewHoldsRename; observation 1 of 2026-12-05, the maintainer's remedy that
	// day, "follow t1's direct rename").
	Past bool
	// Back says that the rename, a folder's job, may carry back, on a disk, a folder's rename of the view and the later
	// renames that carried it on, from the end of their chain to its old name, as a user renamed that folder back
	// directly on another disk: while no rename of the view, done, goes from the job's old name to its new one, those
	// do not hold it when that rename keyed the disk with the folder the job takes, and another holder in BackAt with
	// the folder it holds at the job's new name, as that user's rename back stands there; every other operation of the
	// view holds it as ever (viewHoldsRename; conformance/models/README.md, flaw 50, the maintainer's remedy of
	// 2026-12-06, "back-carried").
	Back bool
	// BackAt gives, for Back, the inode of the folder each disk the pass looked at holds at the job's new name, by disk.
	BackAt map[string]string
}

// BeginHeldRename is BeginRename, which first reads, in its transaction, what hold asks of the view's journal:
// ErrViewHolds, and nothing journaled, when such an operation is there. A nil hold asks nothing.
func BeginHeldRename(ctx context.Context, db *sql.DB, disk, path, target, fileKey string, nowNS int64, hold *ViewHold) (*Op, error) {
	ops, err := BeginHeldRenames(ctx, db, disk, []Rename{{Path: path, Target: target, FileKey: fileKey}}, nowNS, hold)
	if err != nil {
		return nil, err
	}
	return ops[0], nil
}

// Rename is one rename BeginHeldRenames journals.
type Rename struct {
	Path, Target, FileKey string
}

// BeginHeldRenames journals renames on a disk in one transaction, each with its event, as the two of an exchange are
// (specs.md §15.12, A cycle), after what hold asks of the view's journal for each: ErrViewHolds, and nothing journaled,
// when such an operation is there.
func BeginHeldRenames(ctx context.Context, db *sql.DB, disk string, renames []Rename, nowNS int64, hold *ViewHold) ([]*Op, error) {
	ops := make([]*Op, len(renames))
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		if hold != nil {
			for _, r := range renames {
				if held, err := viewHoldsRename(ctx, tx, disk, r.Path, r.Target, r.FileKey, hold); err != nil || held {
					return cmpErr(err, ErrViewHolds)
				}
			}
		}
		for i, r := range renames {
			op := &Op{Disk: disk, Kind: OpRename, Path: r.Path, Path2: r.Target, FileKey: r.FileKey}
			result, err := tx.ExecContext(ctx, "INSERT INTO ops(disk_id, kind, path, path2, file_key, started_ns, state) VALUES (?, 'rename', ?, ?, ?, ?, 'planned')",
				disk, []byte(r.Path), []byte(r.Target), r.FileKey, nowNS)
			if err != nil {
				return fmt.Errorf("journal: %w", err)
			}
			if op.ID, err = result.LastInsertId(); err != nil {
				return fmt.Errorf("journal: %w", err)
			}
			if err := writeEvent(ctx, tx, nowNS, "info", OpRename, op, ""); err != nil {
				return err
			}
			ops[i] = op
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%q: %w", renames[0].Path, err)
	}
	return ops, nil
}

func CountBehind(ctx context.Context, db *sql.DB, disk string) (int64, error) {
	var count int64
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM copies WHERE disk_id = ? AND old_lpath IS NOT NULL", disk).Scan(&count); err != nil {
		return 0, fmt.Errorf("renames: %w", err)
	}
	return count, nil
}

func TradePlaces(ctx context.Context, db *sql.DB, disk string, r, s *RenameRow, hold *ViewHold) error {
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		for _, one := range []struct {
			row *RenameRow
			to  string
		}{{r, r.Target}, {s, r.Place}} {
			if held, err := viewHoldsRename(ctx, tx, disk, one.row.Place, one.to, one.row.FileKey.String, hold); err != nil || held {
				return cmpErr(err, ErrViewHolds)
			}
			var old, key any
			if one.to != one.row.Target {
				old, key = []byte(one.to), keyOf(one.to)
			}
			if _, err := tx.ExecContext(ctx, "UPDATE copies SET old_lpath = ?, old_lpath_key = ?, gone_ns = NULL, gone_kind = NULL WHERE file_id = ? AND disk_id = ?",
				old, key, one.row.FileID, disk); err != nil {
				return fmt.Errorf("copy: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("%q: %w", r.Place, err)
	}
	return nil
}

func CarryRename(ctx context.Context, db *sql.DB, op *Op) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		var first int64
		var from []byte
		err := tx.QueryRowContext(ctx, `SELECT id, path FROM ops WHERE state = 'planned' AND kind = 'rename' AND disk_id = ? AND file_key = ? AND path2 = ? AND id < ?
			AND NOT EXISTS(SELECT 1 FROM view_ops v WHERE `+viewOwns+`) ORDER BY id DESC LIMIT 1`, op.Disk, op.FileKey, []byte(op.Path), op.ID).Scan(&first, &from)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		if err := markOp(ctx, tx, first, OpDone); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE ops SET path = ? WHERE id = ?", from, op.ID); err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		return nil
	})
}

// RenameDone is what a rename of a file leaves.
type RenameDone struct {
	Nlink    int64
	Ctime    sql.NullInt64 // what to record, when it should change
	Unverify bool          // a reprise cannot say whether an edit came before the move
}

// FinishRename says that a copy sits at the operation's target. It keeps old_lpath when the file has
// moved on meanwhile, so that no row is ever said to be at a name it is not at (specs.md §17.2).
func FinishRename(ctx context.Context, db *sql.DB, op *Op, done *RenameDone, links *Links) error {
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		if err := markOp(ctx, tx, op.ID, "done"); err != nil {
			return err
		}
		if err := renameRow(ctx, tx, op.Disk, op.Path, op.Path2, op.FileKey, done); err != nil {
			return err
		}
		return writeLinks(ctx, tx, op.Disk, links)
	})
	if err != nil {
		return fmt.Errorf("%q: %w", op.Path, err)
	}
	return nil
}

const onlyRowOfKeySQL = `SELECT f.id, f.lpath FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = ?1 AND c.file_key = ?2
	AND NOT EXISTS(SELECT 1 FROM copies o WHERE o.disk_id = ?1 AND o.file_key = ?2 AND o.file_id <> c.file_id)`

func renameRow(ctx context.Context, tx *sql.Tx, disk, place, target, fileKey string, done *RenameDone) error {
	var fileID int64
	var path []byte
	// At its place as the row says, whichever way: a rename back while this was planned clears old_lpath.
	err := tx.QueryRowContext(ctx, renameRowSQL, disk, []byte(place), fileKey).Scan(&fileID, &path)
	if isNoRows(err) {
		err = tx.QueryRowContext(ctx, onlyRowOfKeySQL, disk, fileKey).Scan(&fileID, &path)
	}
	switch {
	case isNoRows(err):
		return nil
	case err != nil:
		return fmt.Errorf("copy: %w", err)
	}
	var old, key any
	if string(path) != target {
		old, key = []byte(target), keyOf(target)
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE copies SET old_lpath = ?1, old_lpath_key = ?2, gone_ns = NULL, gone_kind = NULL,
			nlink = ?3, ctime_ns = COALESCE(?4, ctime_ns), verified_ns = CASE WHEN ?5 THEN NULL ELSE verified_ns END,
			moved_ctime_ns = CASE WHEN ?5 THEN NULL WHEN ?4 IS NULL THEN moved_ctime_ns WHEN moved_ctime_ns = ctime_ns THEN ?4 END
		WHERE file_id = ?6 AND disk_id = ?7`,
		old, key, done.Nlink, done.Ctime, done.Unverify, fileID, disk)
	if err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	return nil
}

// FinishFolderRename says that a folder and everything below it sit at the operation's target: each
// copy below it says so, the entries below it follow, and the job goes.
func FinishFolderRename(ctx context.Context, db *sql.DB, op *Op, jobID int64, carried ...string) error {
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		if err := markOp(ctx, tx, op.ID, "done"); err != nil {
			return err
		}
		for _, path := range carried {
			next := op.Path2 + strings.TrimPrefix(path, op.Path)
			if _, err := tx.ExecContext(ctx, carriedSQL, []byte(next), keyOf(next), []byte(path), op.Disk); err != nil {
				return fmt.Errorf("copy: %w", err)
			}
		}
		if err := folderRows(ctx, tx, op.Disk, op.Path, op.Path2, jobID == 0); err != nil {
			return err
		}
		if err := rewriteEntries(ctx, tx, op.Disk, op.Path, op.Path2); err != nil {
			return err
		}
		if jobID != 0 {
			_, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE id = ?", jobID)
			if err != nil {
				return fmt.Errorf("job: %w", err)
			}
			return nil
		}
		return dropJobOfFolder(ctx, tx, op.Disk, op.Path)
	})
	if err != nil {
		return fmt.Errorf("%q: %w", op.Path, err)
	}
	return nil
}

const carriedSQL = `
	UPDATE copies SET old_lpath = ?, old_lpath_key = ?
	WHERE file_id = (SELECT id FROM files WHERE lpath = ?) AND disk_id = ? AND old_lpath IS NULL AND gone_ns IS NULL`

func dropJobOfFolder(ctx context.Context, tx *sql.Tx, disk, from string) error {
	jobs, err := queryAll(ctx, tx, scanFolderJob, folderJobsOfSQL, disk)
	if err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	for _, j := range jobs {
		if j.From != from {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE id = ?", j.ID); err != nil {
			return fmt.Errorf("job: %w", err)
		}
	}
	return nil
}

// folderRows moves the copies of a disk that are behind, below a folder, to below its target. A row whose
// clock runs was not where it says at the last look, and stays as it says, as does a row at its own file's
// path, which nothing told to follow, unless it waits to go to the trash with its deleted file, which looks for it
// where the folder now is, or another copy of its file moved from its path, which that file is to follow: the next look
// says what became of each (specs.md §15.12). In a reprise
// a row can also be at its file's path as a rename back cleared it, with another copy there to say so: that
// copy moved, and must not read as a user's rename. Nor must a row whose clock says moved, as a scan between
// the crash and the reprise reads this very move.
func folderRows(ctx context.Context, tx *sql.Tx, disk, from, to string, reprise bool) error {
	type row struct {
		fileID      int64
		place, file string
	}
	lo, hi := folderRange(from)
	list, err := queryAll(ctx, tx, func(rows *sql.Rows) (row, error) {
		var r row
		var place, file []byte
		if err := rows.Scan(&r.fileID, &place, &file); err != nil {
			return r, fmt.Errorf("read: %w", err)
		}
		r.place, r.file = string(place), string(file)
		return r, nil
	}, folderRowsSQL, disk, lo, hi, reprise)
	if err != nil {
		return fmt.Errorf("copies: %w", err)
	}
	for _, r := range list {
		next := to + strings.TrimPrefix(r.place, from)
		var old, key any
		if next != r.file {
			old, key = []byte(next), keyOf(next)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET old_lpath = ?, old_lpath_key = ?, gone_ns = NULL, gone_kind = NULL WHERE file_id = ? AND disk_id = ?", old, key, r.fileID, disk); err != nil {
			return fmt.Errorf("copy: %w", err)
		}
	}
	return nil
}

// TrashJob is a copy to send to the trash.
type TrashJob struct {
	ID     int64
	FileID int64
	Src    string
	Dst    string
	Reason string
	State  string
	// ThroughView says that the deletion was made through Atoll's own view, so that it stands whatever deletes.direct
	// says, for as long as the job waits for its disk, the view's operation long taken in (specs.md §9, §21.2;
	// conformance/models/README.md, flaw 115, the maintainer's remedy of 2026-12-19, "the job says it"). A job queued
	// before that remedy does not say it.
	ThroughView bool
}

// trashPayload is what a trash job holds beyond its columns (specs.md §9), nothing for most.
type trashPayload struct {
	ThroughView bool `json:"through_view"`
}

// throughViewPayload is the payload of the job of a deletion made through the view.
const throughViewPayload = `{"through_view":true}`

func (j *TrashJob) readPayload(text sql.NullString) error {
	if !text.Valid || text.String == "" {
		return nil
	}
	var data trashPayload
	if err := json.Unmarshal([]byte(text.String), &data); err != nil {
		return fmt.Errorf("job %d: payload: %w", j.ID, err)
	}
	j.ThroughView = data.ThroughView
	return nil
}

const trashJobsSQL = "SELECT id, file_id, src_disk, dst_disk, reason, state, payload FROM jobs WHERE kind = 'trash' AND dst_disk = ? ORDER BY id"

// TrashJobs gives the trash jobs of a disk, by id.
func TrashJobs(ctx context.Context, db *sql.DB, disk string) ([]TrashJob, error) {
	rows, err := db.QueryContext(ctx, trashJobsSQL, disk)
	if err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []TrashJob
	for rows.Next() {
		var j TrashJob
		var payload sql.NullString
		if err := rows.Scan(&j.ID, &j.FileID, &j.Src, &j.Dst, &j.Reason, &j.State, &payload); err != nil {
			return nil, fmt.Errorf("jobs: %w", err)
		}
		if err := j.readPayload(payload); err != nil {
			return nil, err
		}
		list = append(list, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	return list, nil
}

// DropFileJobs removes every queued trash job of a file: the deletion no longer stands.
func DropFileJobs(ctx context.Context, db *sql.DB, fileID int64) error {
	if _, err := db.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND state = ?", fileID, JobQueued); err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	return nil
}

// QueueRenamedJob queues the trash job of a copy whose rename a disk refuses.
func QueueRenamedJob(ctx context.Context, db *sql.DB, fileID int64, disk string) error {
	_, err := db.ExecContext(ctx, "INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) VALUES ('trash', ?, ?, ?, ?, 'renamed')", fileID, disk, disk, JobQueued)
	if err != nil {
		return fmt.Errorf("job: %w", err)
	}
	return nil
}

// GuardRead is what the guard of a disk reads, from rows and events, so that no crash can lose a hold
// (specs.md §15.6).
type GuardRead struct {
	UpTo        sql.NullInt64 // of the last confirm or reject
	LastEventID int64         // of the last confirm or reject
	HasGuard    bool          // a guard event since then
	GuardNS     int64         // the time of that event
	Gone        int64         // copies with gone_kind = gone and no old_lpath, of a file with no copy moved, later than UpTo
	GoneLeft    int64         // those of them with something left to send to the trash
	Events      int64         // copy-gone events within the window, later than UpTo
	EventsLeft  int64         // those with something left to send
}

// The reads of the mass-deletion guard, made at every pass for each disk (specs.md §15.6). Each goes over the events
// of its kinds, and a count over its window, never over the whole log, which only grows (§9): TestGuardReadsUseAnIndex.
const (
	guardAnswerQuery = `SELECT json_extract(data, '$.up_to') FROM events
		WHERE kind IN ('guard-confirm', 'guard-reject') AND json_extract(data, '$.disk') = ?
		ORDER BY id DESC LIMIT 1`
	guardEndQuery = `SELECT id FROM events
		WHERE kind IN ('guard-confirm', 'guard-reject', 'guard-clear') AND json_extract(data, '$.disk') = ?
		ORDER BY id DESC LIMIT 1`
	guardSinceQuery = "SELECT ts_ns FROM events WHERE kind = 'guard' AND id > ? AND json_extract(data, '$.disk') = ? ORDER BY id LIMIT 1"
	copiesGoneQuery = `SELECT count(*), COALESCE(sum(COALESCE(json_extract(data, '$.nothing_left'), 0) = 0), 0) FROM events
		WHERE kind = 'copy-gone' AND ts_ns > ?1 AND json_extract(data, '$.disk') = ?2 AND json_extract(data, '$.gone_ns') > ?3`
)

// ReadGuard reads what the guard of a disk looks at.
func ReadGuard(ctx context.Context, db *sql.DB, disk string, nowNS, windowNS int64) (*GuardRead, error) {
	g := &GuardRead{}
	err := db.QueryRowContext(ctx, guardAnswerQuery, disk).Scan(&g.UpTo)
	if err != nil && !isNoRows(err) {
		return nil, fmt.Errorf("guard of %q: %w", disk, err)
	}
	err = db.QueryRowContext(ctx, guardEndQuery, disk).Scan(&g.LastEventID)
	if err != nil && !isNoRows(err) {
		return nil, fmt.Errorf("guard of %q: %w", disk, err)
	}
	err = db.QueryRowContext(ctx, guardSinceQuery, g.LastEventID, disk).Scan(&g.GuardNS)
	switch {
	case err == nil:
		g.HasGuard = true
	case !isNoRows(err):
		return nil, fmt.Errorf("guard of %q: %w", disk, err)
	}
	upTo := int64(math.MinInt64)
	if g.UpTo.Valid {
		upTo = g.UpTo.Int64
	}
	err = db.QueryRowContext(ctx, `
		SELECT count(*), COALESCE(sum(EXISTS(SELECT 1 FROM copies o WHERE o.file_id = c.file_id AND o.disk_id <> c.disk_id
			AND (o.gone_kind IS NULL OR o.disk_id IN (SELECT id FROM disks WHERE state IN ('missing', 'retired'))))), 0)
		FROM copies c
		WHERE c.disk_id = ?1 AND c.gone_kind = 'gone' AND c.old_lpath IS NULL AND c.gone_ns > ?2
			AND NOT EXISTS(`+movedHere+`)`, disk, upTo).Scan(&g.Gone, &g.GoneLeft)
	if err != nil {
		return nil, fmt.Errorf("guard of %q: %w", disk, err)
	}
	err = db.QueryRowContext(ctx, copiesGoneQuery, nowNS-windowNS, disk, upTo).Scan(&g.Events, &g.EventsLeft)
	if err != nil {
		return nil, fmt.Errorf("guard of %q: %w", disk, err)
	}
	return g, nil
}

// movedHere finds a copy of the same file found moved, on a disk a look can reach: a kind left from before
// a disk went away says nothing now, and must not hide a deletion from the guard (specs.md §15.6).
const movedHere = `SELECT 1 FROM copies o WHERE o.file_id = c.file_id AND o.gone_kind = 'moved' AND o.disk_id IN (SELECT id FROM disks WHERE state NOT IN ('missing', 'retired'))`

// CopiesBefore counts the copies on a disk first seen before a time: those it had when a guard tripped,
// as what landed since must not dilute a hold that stands (specs.md §15.6).
func CopiesBefore(ctx context.Context, db *sql.DB, disk string, ns int64) (int64, error) {
	var count int64
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM copies WHERE disk_id = ? AND first_seen_ns < ? AND state <> 'pending'", disk, ns).Scan(&count); err != nil {
		return 0, fmt.Errorf("copies of %q: %w", disk, err)
	}
	return count, nil
}

// CopyCount counts the copies on a disk, which a pending copy is not yet (specs.md §14.1).
func CopyCount(ctx context.Context, db *sql.DB, disk string) (int64, error) {
	var count int64
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM copies WHERE disk_id = ? AND state <> 'pending'", disk).Scan(&count); err != nil {
		return 0, fmt.Errorf("copies of %q: %w", disk, err)
	}
	return count, nil
}

// WriteGuardClear records that a hold ended by itself, so that the next trip is another one, with a time
// of its own for a confirm to go by.
func WriteGuardClear(ctx context.Context, db *sql.DB, disk string, nowNS int64) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		return insertEvent(ctx, tx, nowNS, "info", EventGuardClear, &eventRow{Disk: disk})
	})
}

// TrashJobState says the state of a copy's trash job, or "" with none.
func TrashJobState(ctx context.Context, db *sql.DB, fileID int64, disk string) (string, error) {
	var state string
	err := db.QueryRowContext(ctx, "SELECT state FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ? LIMIT 1", fileID, disk).Scan(&state)
	if err != nil && !isNoRows(err) {
		return "", fmt.Errorf("job: %w", err)
	}
	return state, nil
}

// leavingQuery gives the files of a stretch of paths that have a trash job queued for a deletion. It walks the paths
// and looks up each file's jobs: a join, without statistics, walked every job instead.
const leavingQuery = `SELECT f.id FROM files f WHERE f.lpath BETWEEN ? AND ? AND EXISTS(
	SELECT 1 FROM jobs j WHERE j.file_id = f.id AND j.kind = 'trash' AND j.state = 'queued' AND j.reason = 'deleted')`

// Leaving gives the ids of the files from first to last by path whose deletion is decided and waits for a trash job:
// a copy made of one now would end its deletion (specs.md §13.4). A plan asks a page of files at a time.
func Leaving(ctx context.Context, db *sql.DB, first, last string) (map[int64]bool, error) {
	rows, err := db.QueryContext(ctx, leavingQuery, []byte(first), []byte(last))
	if err != nil {
		return nil, fmt.Errorf("leaving: %w", err)
	}
	defer func() { _ = rows.Close() }()
	ids := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("leaving: %w", err)
		}
		ids[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leaving: %w", err)
	}
	return ids, nil
}

// QueuedTrash says whether a copy has a trash job queued for that reason: a decision leaves it as it is.
func QueuedTrash(ctx context.Context, db *sql.DB, fileID int64, disk, reason string) (bool, error) {
	var queued bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ? AND state = ? AND reason = ?)",
		fileID, disk, JobQueued, reason).Scan(&queued)
	if err != nil {
		return false, fmt.Errorf("job: %w", err)
	}
	return queued, nil
}

const dropStaleCanceledSQL = `
	DELETE FROM jobs WHERE kind = 'trash' AND state = ? AND NOT EXISTS(
		SELECT 1 FROM copies c WHERE c.file_id = jobs.file_id AND c.disk_id = jobs.dst_disk AND c.old_lpath IS NOT NULL)`

// DropStaleCanceled forgets what a rejection said of a copy no longer behind: whichever way it caught up,
// a later refused rename of it is another question. Each pass asks.
func DropStaleCanceled(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, dropStaleCanceledSQL, JobCanceled)
	if err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	return nil
}

// WriteGuardEvent records that the guard of a disk tripped.
func WriteGuardEvent(ctx context.Context, db *sql.DB, disk string, nowNS int64) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		return insertEvent(ctx, tx, nowNS, "warning", EventGuard, &eventRow{Disk: disk})
	})
}

// GuardPaths gives the paths the guard of a disk holds, in byte order: what is gone there, and the
// trash jobs that wait for it.
func GuardPaths(ctx context.Context, db *sql.DB, disk string, upTo sql.NullInt64) ([]string, error) {
	after := int64(math.MinInt64)
	if upTo.Valid {
		after = upTo.Int64
	}
	rows, err := db.QueryContext(ctx, `
		SELECT COALESCE(c.old_lpath, f.lpath) AS p FROM copies c JOIN files f ON f.id = c.file_id
		WHERE c.disk_id = ?1 AND c.gone_kind = 'gone' AND c.gone_ns > ?2
			AND NOT EXISTS(`+movedHere+`)
		UNION
		SELECT COALESCE(c.old_lpath, f.lpath) AS p FROM jobs j JOIN files f ON f.id = j.file_id
		LEFT JOIN copies c ON c.file_id = j.file_id AND c.disk_id = j.dst_disk
		WHERE j.kind = 'trash' AND j.state = 'queued' AND j.src_disk = ?1
		ORDER BY p`, disk, after)
	if err != nil {
		return nil, fmt.Errorf("guard of %q: %w", disk, err)
	}
	defer func() { _ = rows.Close() }()
	list := []string{}
	for rows.Next() {
		var p []byte
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("guard of %q: %w", disk, err)
		}
		list = append(list, string(p))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("guard of %q: %w", disk, err)
	}
	return list, nil
}

// ConfirmGuard says that what the guard of a disk held up to its last guard event may go: a copy a
// refused rename would send gets its job, as it has no time to be compared with. It says nothing was
// valid when there was nothing to confirm.
func ConfirmGuard(ctx context.Context, db *sql.DB, disk string, nowNS int64, refused []RefusedCopy) (sql.NullInt64, error) {
	return ConfirmGuardBy(ctx, db, disk, nowNS, refused, nil)
}

// ConfirmGuardBy is ConfirmGuard, its event saying who gave the answer.
func ConfirmGuardBy(ctx context.Context, db *sql.DB, disk string, nowNS int64, refused []RefusedCopy, by *Answerer) (sql.NullInt64, error) {
	var upTo sql.NullInt64
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		var err error
		if upTo, err = lastGuard(ctx, tx, disk); err != nil || !upTo.Valid {
			return err
		}
		for _, r := range refused {
			_, err := tx.ExecContext(ctx, "INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) VALUES ('trash', ?, ?, ?, ?, 'renamed')", r.FileID, disk, disk, JobQueued)
			if err != nil {
				return fmt.Errorf("job: %w", err)
			}
		}
		// Nobody was asked about what the guard left out, beside a copy that moved: should that copy stop reading
		// so, the guard asks then.
		_, err = tx.ExecContext(ctx, `
			UPDATE copies AS c SET gone_ns = max(?1, ?2 + 1)
			WHERE c.disk_id = ?3 AND c.gone_kind = 'gone' AND c.old_lpath IS NULL AND c.gone_ns <= ?2 AND EXISTS(`+movedHere+`)`, nowNS, upTo.Int64, disk)
		if err != nil {
			return fmt.Errorf("copies: %w", err)
		}
		return insertEvent(ctx, tx, nowNS, "info", EventGuardConfirm, (&eventRow{Disk: disk, UpTo: &upTo.Int64}).answeredBy(by))
	})
	if err != nil {
		return upTo, fmt.Errorf("guard of %q: %w", disk, err)
	}
	return upTo, nil
}

func lastGuard(ctx context.Context, tx *sql.Tx, disk string) (sql.NullInt64, error) {
	var last int64
	err := tx.QueryRowContext(ctx, guardEndQuery, disk).Scan(&last)
	if err != nil && !isNoRows(err) {
		return sql.NullInt64{}, fmt.Errorf("read: %w", err)
	}
	var at int64
	err = tx.QueryRowContext(ctx, guardSinceQuery, last, disk).Scan(&at)
	switch {
	case isNoRows(err):
		return sql.NullInt64{}, nil
	case err != nil:
		return sql.NullInt64{}, fmt.Errorf("read: %w", err)
	}
	return sql.NullInt64{Int64: at, Valid: true}, nil
}

// RefusedCopy is a copy whose rename a disk refuses, for the guard and for reject.
type RefusedCopy struct {
	FileID int64
	Place  string
}

// RejectGuard says that what the guard of a disk held stays: its gone rows go with nothing sent to the
// trash, a file left with no copy goes, its trash jobs for a deletion go, and a copy that a refused rename would
// send is told never to go. The overwrite of a stale copy that the guard held is no deletion (specs.md §15.6): its
// job stays, from the copy that changed, and runs once the guard no longer stands.
func RejectGuard(ctx context.Context, db *sql.DB, disk string, nowNS int64, refused []RefusedCopy) (sql.NullInt64, error) {
	return RejectGuardBy(ctx, db, disk, nowNS, refused, nil)
}

// RejectGuardBy is RejectGuard, its event saying who gave the answer.
func RejectGuardBy(ctx context.Context, db *sql.DB, disk string, nowNS int64, refused []RefusedCopy, by *Answerer) (sql.NullInt64, error) {
	var upTo sql.NullInt64
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		var err error
		if upTo, err = lastGuard(ctx, tx, disk); err != nil || !upTo.Valid {
			return err
		}
		if err := rejectRows(ctx, tx, disk, upTo.Int64, nowNS); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE jobs SET state = ? WHERE kind = 'trash' AND state = ? AND src_disk = ? AND reason = 'renamed'", JobCanceled, JobQueued, disk); err != nil {
			return fmt.Errorf("jobs: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND state = ? AND src_disk = ? AND reason = 'deleted'", JobQueued, disk); err != nil {
			return fmt.Errorf("jobs: %w", err)
		}
		for _, r := range refused {
			_, err := tx.ExecContext(ctx, "INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) VALUES ('trash', ?, ?, ?, ?, 'renamed')", r.FileID, disk, disk, JobCanceled)
			if err != nil {
				return fmt.Errorf("job: %w", err)
			}
		}
		return insertEvent(ctx, tx, nowNS, "info", EventGuardReject, (&eventRow{Disk: disk, UpTo: &upTo.Int64}).answeredBy(by))
	})
	if err != nil {
		return upTo, fmt.Errorf("guard of %q: %w", disk, err)
	}
	return upTo, nil
}

func rejectRows(ctx context.Context, tx *sql.Tx, disk string, upTo, nowNS int64) error {
	ids, err := queryAll(ctx, tx, func(rows *sql.Rows) (int64, error) {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, fmt.Errorf("read: %w", err)
		}
		return id, nil
	}, `
		SELECT c.file_id FROM copies c
		WHERE c.disk_id = ?1 AND c.gone_kind = 'gone' AND c.gone_ns <= ?2`, disk, upTo)
	if err != nil {
		return fmt.Errorf("rows: %w", err)
	}
	for _, id := range ids {
		var first int64
		if err := tx.QueryRowContext(ctx, "SELECT first_seen_ns FROM copies WHERE file_id = ? AND disk_id = ?", id, disk).Scan(&first); err != nil {
			return fmt.Errorf("copy: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM copies WHERE file_id = ? AND disk_id = ?", id, disk); err != nil {
			return fmt.Errorf("copy: %w", err)
		}
		if err := dropFileIfEmpty(ctx, tx, id); err != nil {
			return err
		}
		// What is left is as after a decision: nothing else would ever say so (specs.md §15.12).
		var sizes, verified int64
		var earliest sql.NullInt64
		if err := tx.QueryRowContext(ctx, "SELECT count(DISTINCT size), count(verified_ns), min(first_seen_ns) FROM copies WHERE file_id = ?", id).Scan(&sizes, &verified, &earliest); err != nil {
			return fmt.Errorf("copies: %w", err)
		}
		change := FileChange{ID: id, DropHash: earliest.Int64 > first || verified == 0, ClearConflict: sizes == 1}
		if err := applyFile(ctx, tx, nowNS, &change); err != nil {
			return err
		}
	}
	return nil
}
