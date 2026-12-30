package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
)

// EventModified is written for a file whose copies a modification made stale (specs.md §9, §15.4).
const EventModified = "modified"

// ReasonOverwritten sends a stale copy to the trash (specs.md §15.4, §17).
const ReasonOverwritten = "overwritten"

// ReasonRebalance sends to the trash an Atoll copy that atoll balance made again where its file's strict settings
// want it (specs.md §13.3, §17).
const ReasonRebalance = "rebalance"

// What a modification decides (specs.md §15.4).
const (
	ModModified = "modified"
	ModMetadata = "metadata"
	ModConflict = "conflict"
)

// ChangedCopy is a copy that changed, as the look before its read found it. Replaced says that another file took
// its name.
type ChangedCopy struct {
	Disk     string
	FileKey  string
	Nlink    int64
	Size     int64
	MtimeNS  int64
	CtimeNS  int64
	BtimeNS  sql.NullInt64
	Mode     int64
	UID, GID uint32
	Replaced bool
	// StampNS is when the look that found it began, the kernel's time then (fsx.StampTime), which its row records, or
	// the newest time the catalog saw while the clock is behind it, as looked_ns (lookedTime); 0 for no look's time,
	// the row's kept (specs.md §9, §15.4).
	StampNS int64
}

// Modification is what a pass decided about a file a copy of which changed. Hash is what the file's hash becomes,
// with its chunks, nil when nothing was read: every changed copy was read when it is not; Reference is the copy read beside, where the file had none; Src is the
// first changed copy, which stale copies are refreshed from; Touched lists the stale ones whose metadata moved, whose
// rows take what the look found, so that their trash jobs find them; Priority is the rule's; Gone lists the disks where nothing
// is left of their copy.
type Modification struct {
	FileID    int64
	Path      string
	Kind      string
	Changed   []ChangedCopy
	Touched   []ChangedCopy
	Stale     []string
	Gone      []string
	Src       string
	Priority  int64
	Hash      []byte
	Chunks    []byte
	Reference string
	// Answered says that a confirm of the mass-modification guard answered it (specs.md §15.6).
	Answered bool
	// Unread says that no copy was read: a metadata change of copies the view only touched, each keeping its
	// verification (takeLookUnread; jobs.recordViewTouched; specs.md §15.4).
	Unread bool
}

// ApplyModification records a modification in one transaction, before anything runs on a disk (specs.md §15.4).
func ApplyModification(ctx context.Context, db *sql.DB, nowNS int64, m *Modification) error {
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		if err := forgetGone(ctx, tx, m); err != nil {
			return err
		}
		switch m.Kind {
		case ModModified:
			return applyModified(ctx, tx, nowNS, m)
		case ModMetadata:
			return applyMetadata(ctx, tx, nowNS, m)
		case ModConflict:
			return applyConflict(ctx, tx, nowNS, m)
		default:
			return fmt.Errorf("unknown modification %q", m.Kind)
		}
	})
	if err != nil {
		return fmt.Errorf("%q: %w", m.Path, err)
	}
	return nil
}

func forgetGone(ctx context.Context, tx *sql.Tx, m *Modification) error {
	for _, disk := range m.Gone {
		if _, err := tx.ExecContext(ctx, "DELETE FROM copies WHERE file_id = ? AND disk_id = ? AND state <> 'pending'", m.FileID, disk); err != nil {
			return fmt.Errorf("copy on %q: %w", disk, err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ? AND state <> 'running'", m.FileID, disk); err != nil {
			return fmt.Errorf("job on %q: %w", disk, err)
		}
	}
	return nil
}

func applyModified(ctx context.Context, tx *sql.Tx, nowNS int64, m *Modification) error {
	// The event says what the mass-modification guard counts: a file whose other copies went stale (specs.md §15.6).
	if len(m.Stale) > 0 {
		data := eventRow{Disk: m.Src, Answered: m.Answered}
		data.setPath(m.Path)
		if err := insertEvent(ctx, tx, nowNS, "info", EventModified, &data); err != nil {
			return err
		}
	}
	compared, err := comparedBefore(ctx, tx, m)
	if err != nil {
		return err
	}
	for i := range m.Changed {
		if err := takeLook(ctx, tx, nowNS, m.FileID, &m.Changed[i], true, m.Hash != nil); err != nil {
			return err
		}
		// A stale copy a replacement of the view landed on holds the file's version from now on (specs.md §15.4; flaw 144
		// of conformance/models/README.md, the maintainer's remedy of 2026-12-20, "the last counts").
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET state = 'ok' WHERE file_id = ? AND disk_id = ? AND state = 'stale'", m.FileID, m.Changed[i].Disk); err != nil {
			return fmt.Errorf("copy on %q: %w", m.Changed[i].Disk, err)
		}
	}
	for i := range m.Touched {
		if err := takeLookUnread(ctx, tx, nowNS, m.FileID, &m.Touched[i]); err != nil {
			return err
		}
	}
	// Its size follows its original, which the end of the pass works out (specs.md §15.12, step 6).
	if _, err := tx.ExecContext(ctx, "UPDATE files SET blake3 = ?, updated_ns = ? WHERE id = ?", m.Hash, nowNS, m.FileID); err != nil {
		return fmt.Errorf("file: %w", err)
	}
	if err := setChunks(ctx, tx, m.FileID, m.Chunks); err != nil {
		return err
	}
	// A deletion no longer stands, and the next plan decides again. A pending copy keeps its job, its source the copy
	// that changed, as a stale copy's refresh, or a copy atoll replicate asked for, is owed to its disk whatever the
	// mode (owed-kept, the maintainer's remedy of 2026-12-08 for flaw 64 of conformance/models/README.md; specs.md
	// §12.3, §14.3, §15.4). It keeps no part an earlier try of it made, nor what that part's chunks, verification and
	// rename recorded, as ReplicateJob.dropPart forgets them: they are of the version before, and a resume trusts the
	// chunks it finds as recorded, reading the source only past them (specs.md §14). The part goes from tmp/ at the next
	// start, as its operation was undone.
	if _, err := tx.ExecContext(ctx, "DELETE FROM job_chunks WHERE job_id IN (SELECT id FROM jobs WHERE file_id = ?1 AND state = ?2 AND "+ownJob+")",
		m.FileID, JobQueued); err != nil {
		return fmt.Errorf("chunks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE jobs SET src_disk = ?2, payload = "+partDropped+" WHERE file_id = ?1 AND state = ?3 AND "+ownJob,
		m.FileID, m.Src, JobQueued); err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE file_id = ?1 AND state = ?2 AND NOT ("+ownJob+")", m.FileID, JobQueued); err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	// A pending copy whose job is running stays too: a modification waits for such a job (specs.md §14.1, §15.4). One
	// with no job goes, as the next plan decides again.
	if _, err := tx.ExecContext(ctx, "DELETE FROM copies AS c WHERE c.file_id = ? AND c.state = 'pending' AND NOT "+jobThere, m.FileID); err != nil {
		return fmt.Errorf("pending copies: %w", err)
	}
	if compared {
		if err := staleWhereNeverRead(ctx, tx, m.FileID, readOnceSQL); err != nil {
			return err
		}
	}
	return markStale(ctx, tx, m, "state = 'stale', verified_ns = NULL, moved_ctime_ns = NULL")
}

func comparedBefore(ctx context.Context, tx *sql.Tx, m *Modification) (bool, error) {
	var hashed bool
	var size int64
	if err := tx.QueryRowContext(ctx, "SELECT blake3 IS NOT NULL, size FROM files WHERE id = ?", m.FileID).Scan(&hashed, &size); err != nil {
		return false, fmt.Errorf("file: %w", err)
	}
	return hashed || len(m.Stale) > 0 || slices.ContainsFunc(m.Changed, func(c ChangedCopy) bool { return c.Size != size }), nil
}

const readOnceSQL = ` AND NOT (created_by = 'user' AND verified_ns IS NULL AND verify_began_ns IS NULL
	AND first_seen_ns > (SELECT f.first_seen_ns FROM files f WHERE f.id = file_id))`

func staleWhereNeverRead(ctx context.Context, tx *sql.Tx, fileID int64, which string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE copies SET state = 'stale', verified_ns = NULL, moved_ctime_ns = NULL
		WHERE file_id = ? AND state IN ('ok', 'surplus', 'unavailable', 'corrupt') AND disk_id IN `+neverReadSQL+which, fileID); err != nil {
		return fmt.Errorf("copies on disks never read again: %w", err)
	}
	return nil
}

// ownJob is the condition of a job of the jobs table that makes a pending copy of its file, ?1.
const ownJob = "kind = 'replicate' AND EXISTS(SELECT 1 FROM copies p WHERE p.file_id = ?1 AND p.disk_id = jobs.dst_disk AND p.state = 'pending')"

// partDropped is a replicate job's payload without its part: the keys of jobPayload that ReplicateJob.dropPart clears.
const partDropped = "CASE WHEN json_valid(payload) THEN json_remove(payload, '$.part', '$.blake3', '$.part_look', '$.placed') ELSE payload END"

// checkDropped is a replicate job's payload with its part's name, and nothing its verification and its rename recorded.
const checkDropped = "CASE WHEN json_valid(payload) THEN json_remove(payload, '$.blake3', '$.part_look', '$.placed') ELSE payload END"

// jobThere is the condition of a copy c whose replicate job is queued or running.
const jobThere = "EXISTS(SELECT 1 FROM jobs j WHERE j.kind = 'replicate' AND j.file_id = c.file_id AND j.dst_disk = c.disk_id AND j.state IN ('queued', 'running'))"

// markStale makes copies stale, each that holds a file with a trash job, refreshed from Src once in the trash
// (specs.md §15.4).
func markStale(ctx context.Context, tx *sql.Tx, m *Modification, set string) error {
	for _, disk := range m.Stale {
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET "+set+" WHERE file_id = ? AND disk_id = ?", m.FileID, disk); err != nil {
			return fmt.Errorf("stale copy: %w", err)
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO jobs(kind, file_id, src_disk, dst_disk, priority, state, reason) SELECT 'trash', ?1, ?2, ?3, ?4, ?5, ?6
			WHERE EXISTS(SELECT 1 FROM copies WHERE file_id = ?1 AND disk_id = ?3 AND file_key IS NOT NULL)`,
			m.FileID, m.Src, disk, m.Priority, JobQueued, ReasonOverwritten)
		if err != nil {
			return fmt.Errorf("job: %w", err)
		}
	}
	return nil
}

// StaleCopy is a stale copy that no queued trash job covers, with the copy it can be made again from.
type StaleCopy struct {
	FileID int64
	Path   string
	Size   int64
	Disk   string
	Src    string
}

// notAsideSQL says that a copy o of the file f is not set aside (solver.SetAside; specs.md §7): it is not a user copy
// first seen after its file and never verified, holding the file as its row says, or no other copy of the file that is
// not one holds it, ok, surplus or unavailable, on a disk that is not failed or retired (adopted-pending, the
// maintainer's remedy of 2026-12-08 for flaw 65 of conformance/models/README.md).
const notAsideSQL = `NOT (o.created_by = 'user' AND o.first_seen_ns > f.first_seen_ns AND o.verified_ns IS NULL AND o.verify_began_ns IS NULL
		AND o.state IN ('ok', 'surplus', 'unavailable')
		AND EXISTS(SELECT 1 FROM copies a JOIN disks ad ON ad.id = a.disk_id
			WHERE a.file_id = o.file_id AND a.disk_id <> o.disk_id AND a.state IN ('ok', 'surplus', 'unavailable')
				AND ad.state NOT IN ('failed', 'retired')
				AND NOT (a.created_by = 'user' AND a.first_seen_ns > f.first_seen_ns AND a.verified_ns IS NULL AND a.verify_began_ns IS NULL)))`

// staleNoJobSQL finds, through the index of the stale copies, those that hold a file and that no queued trash job
// covers, of a file that is neither in conflict nor corrupt and has a copy to make them again from: the first ok or
// surplus one by disk position, never one set aside, which may hold an older version a disk added brought (notAsideSQL;
// specs.md §13.4). Those are the copies whose overwrite would stand (specs.md §15.4, §15.12).
const staleNoJobSQL = `
	SELECT c.file_id, f.lpath, f.size, c.disk_id,
		(SELECT o.disk_id FROM copies o JOIN disks d ON d.id = o.disk_id
			WHERE o.file_id = c.file_id AND o.state IN ('ok', 'surplus') AND ` + notAsideSQL + ` ORDER BY d.position LIMIT 1)
	FROM copies c JOIN files f ON f.id = c.file_id
	WHERE c.state = 'stale' AND (?1 = '' OR c.disk_id = ?1) AND c.file_key IS NOT NULL AND f.state NOT IN ('conflict', 'corrupt')
		AND EXISTS(SELECT 1 FROM copies o WHERE o.file_id = c.file_id AND o.state IN ('ok', 'surplus') AND ` + notAsideSQL + `)
		AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.kind = 'trash' AND j.file_id = c.file_id AND j.dst_disk = c.disk_id AND j.state = 'queued')
	ORDER BY c.disk_id, c.file_id`

// StaleWithoutJob gives the stale copies that have lost their trash job and would have it stand, on one disk or, with
// none given, on all: by disk, then by file. A decision that drops every job of a file drops that one too, as a
// rename seen after a deletion does, and nothing else would ever send the copy to the trash (specs.md §15.4).
func StaleWithoutJob(ctx context.Context, db *sql.DB, disk string) ([]StaleCopy, error) {
	rows, err := db.QueryContext(ctx, staleNoJobSQL, disk)
	if err != nil {
		return nil, fmt.Errorf("stale copies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []StaleCopy
	for rows.Next() {
		var s StaleCopy
		var path []byte
		if err := rows.Scan(&s.FileID, &path, &s.Size, &s.Disk, &s.Src); err != nil {
			return nil, fmt.Errorf("stale copies: %w", err)
		}
		s.Path = string(path)
		list = append(list, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("stale copies: %w", err)
	}
	return list, nil
}

// QueueOverwrite gives a stale copy its trash job again, to be made again from src once in the trash, as markStale
// queued it: only while the copy is stale, holds a file, and has no trash job queued.
func QueueOverwrite(ctx context.Context, db *sql.DB, fileID int64, src, disk string, priority int64) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO jobs(kind, file_id, src_disk, dst_disk, priority, state, reason) SELECT 'trash', ?1, ?2, ?3, ?4, ?5, ?6
		WHERE EXISTS(SELECT 1 FROM copies WHERE file_id = ?1 AND disk_id = ?3 AND state = 'stale' AND file_key IS NOT NULL)
			AND NOT EXISTS(SELECT 1 FROM jobs WHERE kind = 'trash' AND file_id = ?1 AND dst_disk = ?3 AND state = ?5)`,
		fileID, src, disk, priority, JobQueued, ReasonOverwritten)
	if err != nil {
		return fmt.Errorf("job: %w", err)
	}
	return nil
}

// FilesWithStale gives the files that hold a stale copy, through the index of the stale copies, by id, but those a
// trash job for another reason than a refresh stands for, as a deletion's: those a pass looks at for one with no copy in
// sync left (specs.md §15.4).
func FilesWithStale(ctx context.Context, db *sql.DB) ([]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT c.file_id FROM copies c WHERE c.state = 'stale'
		AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.file_id = c.file_id AND j.kind = 'trash' AND j.state IN (?, ?) AND j.reason <> ?)
		ORDER BY c.file_id`, JobQueued, JobRunning, ReasonOverwritten)
	if err != nil {
		return nil, fmt.Errorf("stale copies: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("stale copies: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("stale copies: %w", err)
	}
	return ids, nil
}

// TakeBack gives a file whose copies in sync are all gone the version its stale copy on disk holds, in one
// transaction: that copy is ok, unverified, as its row found it, the file takes its size and modification time and
// loses its hash, to be read again, the copies of the version gone, all on disks failed or out of the pool, are stale,
// and the queued jobs of the file go, with the pending copies they made, as the next plan decides again (specs.md
// §15.4; conformance/models/README.md, flaws 153 and 154, the maintainer's remedies of 2026-12-21, "the old one comes
// back", "the old one stays").
func TakeBack(ctx context.Context, db *sql.DB, nowNS, fileID int64, disk string) error {
	return inTransaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET state = 'stale', verified_ns = NULL, moved_ctime_ns = NULL WHERE file_id = ? AND state IN ('ok', 'surplus', 'corrupt')", fileID); err != nil {
			return fmt.Errorf("copies: %w", err)
		}
		res, err := tx.ExecContext(ctx, "UPDATE copies SET state = 'ok' WHERE file_id = ? AND disk_id = ? AND state = 'stale' AND size IS NOT NULL AND mtime_ns IS NOT NULL", fileID, disk)
		if err != nil {
			return fmt.Errorf("copy on %q: %w", disk, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("copy on %q: %w", disk, err)
		}
		if n != 1 {
			return fmt.Errorf("copy on %q: %d stale copies to take back", disk, n)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE files SET blake3 = NULL, updated_ns = ?3,
			size = (SELECT size FROM copies WHERE file_id = ?1 AND disk_id = ?2),
			mtime_ns = (SELECT mtime_ns FROM copies WHERE file_id = ?1 AND disk_id = ?2) WHERE id = ?1`, fileID, disk, nowNS); err != nil {
			return fmt.Errorf("file: %w", err)
		}
		if err := setChunks(ctx, tx, fileID, nil); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM job_chunks WHERE job_id IN (SELECT id FROM jobs WHERE file_id = ? AND state = ?)", fileID, JobQueued); err != nil {
			return fmt.Errorf("chunks: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE file_id = ? AND state = ?", fileID, JobQueued); err != nil {
			return fmt.Errorf("jobs: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM copies AS c WHERE c.file_id = ? AND c.state = 'pending' AND NOT "+jobThere, fileID); err != nil {
			return fmt.Errorf("pending copies: %w", err)
		}
		return nil
	})
}

// applyMetadata records a metadata-only change, once its time has reached each copy it could (specs.md §15.4).
func applyMetadata(ctx context.Context, tx *sql.Tx, nowNS int64, m *Modification) error {
	for i := range m.Changed {
		if m.Unread {
			if err := takeLookUnread(ctx, tx, nowNS, m.FileID, &m.Changed[i]); err != nil {
				return err
			}
			continue
		}
		if err := takeLook(ctx, tx, nowNS, m.FileID, &m.Changed[i], false, true); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE copies SET state = 'ok' WHERE file_id = ? AND disk_id = ? AND state = 'stale'", m.FileID, m.Changed[i].Disk); err != nil {
			return fmt.Errorf("copy on %q: %w", m.Changed[i].Disk, err)
		}
	}
	for i := range m.Touched {
		if err := takeLookUnread(ctx, tx, nowNS, m.FileID, &m.Touched[i]); err != nil {
			return err
		}
	}
	// A copy replaced, even by the same content, is a change, never a deletion: a deletion decided before its read no
	// longer stands, and its trash job would send the file found there to the trash (specs.md §15.4; flaw 59 of
	// conformance/models/README.md, metadata-drops). A stale copy's own job comes back in the pass (StaleWithoutJob).
	if slices.ContainsFunc(m.Changed, func(c ChangedCopy) bool { return c.Replaced }) {
		if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND state = ?", m.FileID, JobQueued); err != nil {
			return fmt.Errorf("jobs: %w", err)
		}
	}
	if err := markStale(ctx, tx, m, "state = 'stale'"); err != nil {
		return err
	}
	if m.Reference == "" {
		return nil
	}
	// The file had no hash: what both copies read is its content.
	if _, err := tx.ExecContext(ctx, "UPDATE files SET blake3 = ?, updated_ns = ? WHERE id = ?", m.Hash, nowNS, m.FileID); err != nil {
		return fmt.Errorf("file: %w", err)
	}
	if err := setChunks(ctx, tx, m.FileID, m.Chunks); err != nil {
		return err
	}
	// nowNS is when the pass began, before any read (racy-conflict, specs.md §16).
	if _, err := tx.ExecContext(ctx, "UPDATE copies SET verified_ns = ?1, verify_began_ns = ?1 WHERE file_id = ?2 AND disk_id = ?3", nowNS, m.FileID, m.Reference); err != nil {
		return fmt.Errorf("reference: %w", err)
	}
	return nil
}

// applyConflict keeps every version, each changed copy's row taking what a look found of it (takeVersion): nothing
// says which one a copy's hash describes any more, and a stale copy that changed is no longer what its trash job was
// decided on.
func applyConflict(ctx context.Context, tx *sql.Tx, nowNS int64, m *Modification) error {
	if _, err := tx.ExecContext(ctx, setConflictSQL, nowNS, m.FileID); err != nil {
		return fmt.Errorf("file: %w", err)
	}
	for i := range m.Changed {
		disk := m.Changed[i].Disk
		if err := takeVersion(ctx, tx, nowNS, m.FileID, &m.Changed[i]); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ? AND state = ? AND reason = ?",
			m.FileID, disk, JobQueued, ReasonOverwritten)
		if err != nil {
			return fmt.Errorf("job: %w", err)
		}
	}
	return nil
}

// RecordVersions records what a look found of copies that changed, of a file nothing is decided of: versions, those of a
// file in conflict, whose rows take it whole, and sized, those of a corrupt file a repair has yet to settle, whose rows
// take the size alone, so that the repair still sees that they changed. Atoll's own view presents each at the size it
// has, and atoll conflicts list gives it (specs.md §15.4, §15.7; flaw 125 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-19).
func RecordVersions(ctx context.Context, db *sql.DB, nowNS, fileID int64, versions, sized []ChangedCopy) error {
	err := inTransaction(ctx, db, func(tx *sql.Tx) error {
		for i := range versions {
			if err := takeVersion(ctx, tx, nowNS, fileID, &versions[i]); err != nil {
				return err
			}
		}
		for i := range sized {
			if _, err := tx.ExecContext(ctx, "UPDATE copies SET size = ? WHERE file_id = ? AND disk_id = ?", sized[i].Size, fileID, sized[i].Disk); err != nil {
				return fmt.Errorf("size on %q: %w", sized[i].Disk, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("versions of %d: %w", fileID, err)
	}
	return nil
}

// takeVersion gives a copy of a file in conflict that changed what a look found of it, read against nothing any more. A
// stale one is ok from then on, a version like the others, as a corrupt one that changed is (specs.md §16.1; flaw 126 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-19): before, kept by its user, the last copy of its
// file, it was presented nowhere and never copied again. Whose copy it is, and when it was first seen, stay. A copy still
// to make from it starts from nothing (startAgain): its row now says what the disk holds, so that a resume would trust
// the chunks of the version before and make a copy of both, the file's hash with it where it had none.
func takeVersion(ctx context.Context, tx *sql.Tx, nowNS, fileID int64, c *ChangedCopy) error {
	if err := takeLookUnread(ctx, tx, nowNS, fileID, c); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE copies SET verified_ns = NULL, moved_ctime_ns = NULL, verify_began_ns = NULL, state = CASE state WHEN 'stale' THEN 'ok' ELSE state END WHERE file_id = ? AND disk_id = ?",
		fileID, c.Disk)
	if err != nil {
		return fmt.Errorf("copy on %q: %w", c.Disk, err)
	}
	return startAgain(ctx, tx, fileID, c.Disk)
}

// startAgain has each copy of a file still to make from a disk start from nothing, its version there recorded anew
// (flaw 130 of conformance/models/README.md, the maintainer's remedy of 2026-12-19): its job forgets the chunk hashes of
// the part an earlier try made, and what that part's verification and its rename recorded. A job queued forgets the part
// too. One that runs, its operation left planned on a disk away, keeps its name, as only that operation's reprise says
// what stands there: the part it leaves is compared with the source from its start, and a copy it finds at its place,
// made of the version before, is recorded unverified, and gives neither its file nor its source a hash.
func startAgain(ctx context.Context, tx *sql.Tx, fileID int64, src string) error {
	const from = "file_id = ? AND src_disk = ? AND kind = 'replicate'"
	if _, err := tx.ExecContext(ctx, "DELETE FROM job_chunks WHERE job_id IN (SELECT id FROM jobs WHERE "+from+")", fileID, src); err != nil {
		return fmt.Errorf("chunks: %w", err)
	}
	_, err := tx.ExecContext(ctx, "UPDATE jobs SET payload = CASE WHEN state = 'running' THEN "+checkDropped+" ELSE "+partDropped+" END WHERE "+from, fileID, src)
	if err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	return nil
}

// takeLook gives a changed copy what the look before its read found. A replaced copy is another file, first seen
// now. A modification makes a copy the user's; a metadata change keeps who made it. A copy read is verified now, the
// pass having begun before its read (racy-conflict, specs.md §16).
func takeLook(ctx context.Context, tx *sql.Tx, nowNS, fileID int64, c *ChangedCopy, makeUser, verified bool) error {
	var verifiedNS sql.NullInt64
	if verified {
		verifiedNS = sql.NullInt64{Int64: nowNS, Valid: true}
	}
	looked, err := lookedTime(ctx, tx, nowNS, c.StampNS)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE copies SET file_key = ?3, nlink = ?4, size = ?5, mtime_ns = ?6, ctime_ns = ?7, btime_ns = ?8, verified_ns = ?9,
			verify_began_ns = CASE WHEN ?9 IS NULL THEN verify_began_ns ELSE ?12 END,
			created_by = CASE WHEN ?10 THEN 'user' ELSE created_by END,
			first_seen_ns = CASE WHEN ?11 THEN ?12 ELSE first_seen_ns END,
			mode = ?13, uid = ?14, gid = ?15, looked_ns = coalesce(?16, looked_ns), gone_ns = NULL, gone_kind = NULL
		WHERE file_id = ?1 AND disk_id = ?2`,
		fileID, c.Disk, c.FileKey, c.Nlink, c.Size, c.MtimeNS, c.CtimeNS, c.BtimeNS, verifiedNS, makeUser, c.Replaced, nowNS, c.Mode, c.UID, c.GID,
		looked)
	if err != nil {
		return fmt.Errorf("copy on %q: %w", c.Disk, err)
	}
	return nil
}

// takeLookUnread gives a copy what a look found of it, unread, its verification kept. Of one the view only touched, what
// the view did changed nothing of its content, and the read that verified it began before the change time it holds now,
// so that a mismatch a later scrub finds in it is a conflict, never rot (racy-conflict, specs.md §15.4, §16).
func takeLookUnread(ctx context.Context, tx *sql.Tx, nowNS, fileID int64, c *ChangedCopy) error {
	looked, err := lookedTime(ctx, tx, nowNS, c.StampNS)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE copies SET file_key = ?3, nlink = ?4, size = ?5, mtime_ns = ?6, ctime_ns = ?7, btime_ns = ?8, mode = ?9, uid = ?10, gid = ?11,
			looked_ns = coalesce(?12, looked_ns), gone_ns = NULL, gone_kind = NULL
		WHERE file_id = ?1 AND disk_id = ?2`,
		fileID, c.Disk, c.FileKey, c.Nlink, c.Size, c.MtimeNS, c.CtimeNS, c.BtimeNS, c.Mode, c.UID, c.GID, looked)
	if err != nil {
		return fmt.Errorf("copy on %q: %w", c.Disk, err)
	}
	return nil
}

// setChunks gives a file the chunk hashes of its hash, none when it has none. An empty file has no chunk, and so no
// row (specs.md §16).
func setChunks(ctx context.Context, tx *sql.Tx, fileID int64, chunks []byte) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM file_chunks WHERE file_id = ?", fileID); err != nil {
		return fmt.Errorf("chunks: %w", err)
	}
	if len(chunks) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO file_chunks(file_id, chunks) VALUES (?, ?)", fileID, chunks); err != nil {
		return fmt.Errorf("chunks: %w", err)
	}
	return nil
}

// refreshStale keeps the row of a stale copy that reached the trash, as a pending copy with its replicate job from
// the copy that changed, and says whether it did: what the stale copy held stays held (specs.md §15.4). Without its
// trash job, which a later decision may have dropped, nothing says where to copy from, and the row goes as for any
// other reason.
func refreshStale(ctx context.Context, tx *sql.Tx, op *Op, fileID int64) (bool, error) {
	var reason string
	var deletedNS int64
	err := tx.QueryRowContext(ctx, staleTrashSQL, []byte(op.Path), op.ID).Scan(&reason, &deletedNS)
	switch {
	case isNoRows(err):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("trash: %w", err)
	case reason != ReasonOverwritten:
		return false, nil
	}
	var src string
	var priority int64
	err = tx.QueryRowContext(ctx, "SELECT src_disk, priority FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ? AND reason = ?",
		fileID, op.Disk, ReasonOverwritten).Scan(&src, &priority)
	switch {
	case isNoRows(err):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("job: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE copies SET state = 'pending', created_by = 'atoll', file_key = NULL, nlink = NULL, size = NULL, mtime_ns = NULL,
			ctime_ns = NULL, btime_ns = NULL, first_seen_ns = ?3, verified_ns = NULL, moved_ctime_ns = NULL, gone_ns = NULL, gone_kind = NULL,
			old_lpath = NULL, old_lpath_key = NULL, mode = NULL, uid = NULL, gid = NULL
		WHERE file_id = ?1 AND disk_id = ?2`, fileID, op.Disk, deletedNS)
	if err != nil {
		return false, fmt.Errorf("pending copy: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM jobs WHERE kind = 'trash' AND file_id = ? AND dst_disk = ?", fileID, op.Disk); err != nil {
		return false, fmt.Errorf("job: %w", err)
	}
	// The job says what it is, so that it waits for no window (specs.md §12.3).
	payload, err := (&ReplicateJob{Refresh: true}).payload()
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO jobs(kind, file_id, src_disk, dst_disk, priority, state, payload) VALUES ('replicate', ?, ?, ?, ?, ?, ?)",
		fileID, src, op.Disk, priority, JobQueued, payload)
	if err != nil {
		return false, fmt.Errorf("job: %w", err)
	}
	return true, nil
}
