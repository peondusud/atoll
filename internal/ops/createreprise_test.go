package ops

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
)

// The reprise of a copy made on a disk, an operation create (specs.md §14.2, §17.2): a copy of a job's, of a trash
// entry to another disk, and one whose job went meanwhile.

// toCopy turns a pool into one whose disk, t1, is to hold a copy of Films/a, a file of another disk, t2: the file its
// scan found on t1, its copy moved in the catalog to t2, its name gone from t1, and a job queued to copy it there, its
// copy on t1 pending (specs.md §14.1). It gives that job.
func (p *pool) toCopy() *catalog.ReplicateJob {
	p.t.Helper()
	for _, query := range []string{
		`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state)
			VALUES ('t2', '8d2e4c61-0f3a-4b7e-9c15-6a2b3d4e5f70', 'ext4', '/mnt/t2', 'media', 'Atoll', 'data', 1, '[]', 'online')`,
		"UPDATE copies SET disk_id = 't2' WHERE file_id = (SELECT id FROM files WHERE lpath = CAST('Films/a' AS BLOB))",
	} {
		if _, err := p.db.ExecContext(p.t.Context(), query); err != nil {
			p.t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(p.mount, "media", "Films", "a")); err != nil {
		p.t.Fatal(err)
	}
	id := int64(p.count("SELECT id FROM files WHERE lpath = CAST('Films/a' AS BLOB)"))
	if err := catalog.QueueReplicate(p.t.Context(), p.db, repriseNow, []catalog.Queue{{FileID: id, Src: "t2", Dst: "t1"}}); err != nil {
		p.t.Fatal(err)
	}
	list, err := catalog.ReplicateJobs(p.t.Context(), p.db, "")
	if err != nil || len(list) != 1 {
		p.t.Fatalf("%d jobs: %v", len(list), err)
	}
	return &list[0]
}

// copyHow says how copyRun makes a copy.
type copyHow struct {
	// job is the job the copy is for, nil for none: what is verified and placed is recorded for it.
	job *catalog.ReplicateJob
	// verified may change what is recorded of the part as verified, before it is.
	verified func(look *catalog.PartLook)
	// unplaced stops the copy right after its rename, before the change time it gave is recorded, as a crash there does.
	unplaced bool
}

// errUnplaced is what a copy stopped before its change time is recorded gives.
var errUnplaced = errors.New("stopped before the change time is recorded")

// copyRun is what a job does on the disk it copies to, its source read and verified elsewhere: the part made and its
// inode recorded, the file's bytes written into it and synced, what it is then recorded as verified, then the part placed
// at its name, the change time its rename gave recorded right after (specs.md §14.2).
func (p *pool) copyRun(op *Op, data string, how copyHow) func(d *Disk) error {
	ctx := p.t.Context()
	return func(d *Disk) error {
		part, err := d.MakePart(op)
		if err != nil {
			return err
		}
		defer func() { _ = part.Close() }()
		if err := catalog.SetCreateKey(ctx, p.db, op, keyOf(&part.Stat)); err != nil {
			return err //nolint:wrapcheck // a test's
		}
		if _, err := part.WriteAt([]byte(data), 0); err != nil {
			return err //nolint:wrapcheck // a test's
		}
		if err := part.Sync(); err != nil {
			return err //nolint:wrapcheck // a test's
		}
		st, err := part.Info()
		if err != nil {
			return err //nolint:wrapcheck // a test's
		}
		look, err := LookOf(&st)
		if err != nil {
			return err
		}
		if how.verified != nil {
			how.verified(&look)
		}
		if how.job != nil {
			sum, _, err := integrity.HashReader(ctx, strings.NewReader(data))
			if err != nil {
				return err //nolint:wrapcheck // a test's
			}
			if err := catalog.RecordVerified(ctx, p.db, how.job, sum[:], &look); err != nil {
				return err //nolint:wrapcheck // a test's
			}
		}
		_, err = d.PlacePart(op, op.Path, func(placed *fsx.Stat) error {
			switch {
			case how.unplaced:
				return errUnplaced
			case how.job == nil:
				return nil
			}
			look, err := LookOf(placed)
			if err != nil {
				return err
			}
			return catalog.RecordPlaced(ctx, p.db, how.job, op, look.CtimeNS) //nolint:wrapcheck // a test's
		})
		return err
	}
}

// jobPart says what the catalog holds of a job: its state, and the part it owns, "" for none.
func (p *pool) jobPart(id int64) (state, part string) {
	p.t.Helper()
	var name sql.NullString
	if err := p.db.QueryRowContext(p.t.Context(), "SELECT state, json_extract(payload, '$.part') FROM jobs WHERE id = ?", id).Scan(&state, &name); err != nil {
		p.t.Fatal(err)
	}
	return state, name.String
}

// copyAt says what the catalog records of the copy at a path on t1: its state, its inode and whether it is verified;
// no state for none.
func (p *pool) copyAt(path string) (state, key string, verified bool) {
	p.t.Helper()
	var k sql.NullString
	var v sql.NullInt64
	err := p.db.QueryRowContext(p.t.Context(), `SELECT c.state, c.file_key, c.verified_ns FROM copies c JOIN files f ON f.id = c.file_id
		WHERE f.lpath = CAST(? AS BLOB) AND c.disk_id = 't1'`, path).Scan(&state, &k, &v)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", "", false
	case err != nil:
		p.t.Fatal(err)
	}
	return state, k.String, v.Valid
}

// A copy a kill cut short at any write is resolved by the reprise from what its name and its part hold: at its name,
// it is recorded as its job would have recorded it, the job gone; not there, the job is queued again, keeping its part
// when that is still in tmp/, as a crash is no failed attempt (specs.md §14.2, §17.2). A copy of a trash entry to this
// disk is recorded as a restored copy, the user's (specs.md §17.4), and one whose job went meanwhile as what is found;
// undone, either loses its part, its operation's alone.
func TestTheRepriseOfACopyMade(t *testing.T) {
	film := func(mount string) {
		put(t, mount, "media/Films/a", "film")
		put(t, mount, "media/Films/other", "x")
	}
	var op *Op
	var job *catalog.ReplicateJob
	// Without RENAME_NOREPLACE, a kill between the link and the unlink leaves the copy at both its names: the part's
	// goes, and the copy is done.
	for _, driver := range []struct {
		name string
		fail func(call, name string) error
	}{{"ext4", nil}, {"ntfs-3g", asNTFS3G}} {
		reprise(t, repriseCase{name: "a job's copy, " + driver.name, driver: driver.fail, prepare: film,
			start: func(p *pool) (*Op, func(d *Disk) error) {
				job = p.toCopy()
				var err error
				if op, err = catalog.BeginCreate(p.t.Context(), p.db, job, repriseNow); err != nil {
					p.t.Fatal(err)
				}
				return op, p.copyRun(op, "film", copyHow{job: job})
			},
			done: func(p *pool) bool {
				state, key, _ := p.copyAt("Films/a")
				return holding(p.mount, "media/Films/a", "film") && absent(p.mount, "Atoll/tmp/"+op.Path2) && state == "ok" &&
					key == keyAt(p.t, p.mount, "media/Films/a") && p.count("SELECT count(*) FROM jobs") == 0
			},
			undone: func(p *pool) bool {
				state, part := p.jobPart(job.ID)
				copyState, _, _ := p.copyAt("Films/a")
				kept := part == op.Path2 && !absent(p.mount, "Atoll/tmp/"+op.Path2) || part == "" && absent(p.mount, "Atoll/tmp/"+op.Path2)
				return absent(p.mount, "media/Films/a") && state == catalog.JobQueued && kept && copyState == "pending"
			},
		})
	}
	for _, tc := range []struct {
		name  string
		begin func(p *pool) *Op
		// state is what the copy is recorded as once done.
		state string
	}{
		{"a trash entry's copy", func(p *pool) *Op {
			op, err := catalog.BeginRestoreTo(p.t.Context(), p.db, "t1", &catalog.TrashEntry{Path: "Films/b", Disk: "t2"}, repriseNow)
			if err != nil {
				p.t.Fatal(err)
			}
			return op
		}, "ok"},
		{"a copy whose job went", func(p *pool) *Op {
			job := p.toCopy()
			op, err := catalog.BeginCreate(p.t.Context(), p.db, job, repriseNow)
			if err != nil {
				p.t.Fatal(err)
			}
			if _, err := p.db.ExecContext(p.t.Context(), "DELETE FROM jobs"); err != nil {
				p.t.Fatal(err)
			}
			return op
		}, "ok"},
	} {
		reprise(t, repriseCase{name: tc.name, prepare: film,
			start: func(p *pool) (*Op, func(d *Disk) error) {
				op = tc.begin(p)
				return op, p.copyRun(op, "film", copyHow{})
			},
			done: func(p *pool) bool {
				state, key, _ := p.copyAt(op.Path)
				return holding(p.mount, "media/"+op.Path, "film") && absent(p.mount, "Atoll/tmp/"+op.Path2) && state == tc.state &&
					key == keyAt(p.t, p.mount, "media/"+op.Path)
			},
			undone: func(p *pool) bool { return absent(p.mount, "media/"+op.Path) && absent(p.mount, "Atoll/tmp/"+op.Path2) },
		})
	}
}

// A copy found at its name by the reprise is recorded with what its part was when verified, never with what a write
// since its rename left there: the change time its job recorded right after the rename tells such a write, and the row
// is then the part's, whose change time the next look finds moved, an edit (specs.md §14.2). With no change time
// recorded, a change time the part was not verified with may be a write's: the copy is recorded unverified, with the
// change time found.
func TestTheRepriseRecordsACopyAsItWasVerified(t *testing.T) {
	film := func(mount string) {
		put(t, mount, "media/Films/a", "film")
		put(t, mount, "media/Films/other", "x")
	}
	t.Run("written into once placed", func(t *testing.T) {
		p := newPool(t, film)
		job := p.toCopy()
		op, err := catalog.BeginCreate(t.Context(), p.db, job, repriseNow)
		if err != nil {
			t.Fatal(err)
		}
		var verified catalog.PartLook
		if err := p.copyRun(op, "film", copyHow{job: job, verified: func(look *catalog.PartLook) { verified = *look }})(p.disk(nil)); err != nil {
			t.Fatal(err)
		}
		full := filepath.Join(p.mount, "media", "Films", "a")
		writeInPlace(t, full, "a film, written into")
		setMtimeAt(t, full, time.Unix(2000, 0))
		if _, err := p.recover(); err != nil || p.opState(op.ID) != "done" {
			t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
		}
		if size, mtime, ctime := p.recorded("Films/a", "size"), p.recorded("Films/a", "mtime_ns"), p.recorded("Films/a", "ctime_ns"); size != verified.Size ||
			mtime != verified.MtimeNS || ctime != verified.CtimeNS {
			t.Errorf("the row records %d bytes, times %d and %d; the part was verified with %+v", size, mtime, ctime, verified)
		}
		if state, _, isVerified := p.copyAt("Films/a"); state != "ok" || !isVerified {
			t.Errorf("the copy is %s, verified %v", state, isVerified)
		}
	})
	t.Run("no change time recorded, another found", func(t *testing.T) {
		p := newPool(t, film)
		job := p.toCopy()
		op, err := catalog.BeginCreate(t.Context(), p.db, job, repriseNow)
		if err != nil {
			t.Fatal(err)
		}
		// Recorded verified with a change time a second before the part's, so that the one found is not it, whatever
		// the clock's grain.
		var verified catalog.PartLook
		how := copyHow{job: job, unplaced: true, verified: func(look *catalog.PartLook) {
			look.CtimeNS -= int64(time.Second)
			verified = *look
		}}
		if err := p.copyRun(op, "film", how)(p.disk(nil)); !errors.Is(err, errUnplaced) || !holding(p.mount, "media/Films/a", "film") {
			t.Fatalf("not stopped once the part was at its name: %v", err)
		}
		if _, err := p.recover(); err != nil || p.opState(op.ID) != "done" {
			t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
		}
		st := statAt(t, p.mount, "media/Films/a")
		if size, mtime, ctime := p.recorded("Films/a", "size"), p.recorded("Films/a", "mtime_ns"), p.recorded("Films/a", "ctime_ns"); size != verified.Size ||
			mtime != verified.MtimeNS || ctime != TimeOf(st.Ctime).Int64 {
			t.Errorf("the row records %d bytes, times %d and %d; the part was verified with %+v", size, mtime, ctime, verified)
		}
		if state, key, isVerified := p.copyAt("Films/a"); state != "ok" || isVerified || key != keyOf(&st) {
			t.Errorf("the copy is %s, inode %s, verified %v", state, key, isVerified)
		}
	})
}

// What a part holds says how much of a copy is made: its size, nothing when it is not there; a disk that fails the look
// says so, never an empty part (invariant 4).
func TestPartSize(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "Atoll/tmp/5.part", "half a film")
	d := openAt(t, mount, nil)
	if size, err := d.PartSize("5.part"); err != nil || size != int64(len("half a film")) {
		t.Errorf("a part: %d, %v", size, err)
	}
	if size, err := d.PartSize("6.part"); err != nil || size != 0 {
		t.Errorf("no part: %d, %v", size, err)
	}
	if size, err := openAt(t, mount, (&failingOn{call: "stat", name: "5.part"}).fail).PartSize("5.part"); !errors.Is(err, syscall.EIO) || size != 0 {
		t.Errorf("a look that fails: %d, %v", size, err)
	}
	d.ino++
	if _, err := d.PartSize("5.part"); !errors.Is(err, ErrDiskLost) {
		t.Errorf("another folder at the mount: %v", err)
	}
}
