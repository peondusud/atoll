package catalog

import (
	"database/sql"
	"maps"
	"testing"
)

// xattrBench is a catalog with two disks, a file A/a.mkv with a copy on each, inode 7 changed at 100 on u1 and inode 8
// changed at 200 on u2, and the folder A on each, inode 3 on u1 and 4 on u2.
func xattrBench(t *testing.T) *testDB {
	t.Helper()
	b := openForOps(t)
	for i, d := range []string{"u1", "u2"} {
		b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state, time_precision_ns)
			VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', ?, '[]', 'online', 1)`, d, d, "/"+d, i)
	}
	b.exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (1, ?, 1, 1, 1, 'deferred', 'ok', 1, 1)", []byte("A/a.mkv"))
	b.exec("INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (1, 'u1', '7', 1, 1, 1, 100, 'user', 1, 'ok'), (1, 'u2', '8', 1, 1, 1, 200, 'atoll', 1, 'ok')")
	b.exec("INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, file_key) VALUES (?, 'u1', 'dir', 493, 1, 'user', '3'), (?, 'u2', 'dir', 493, 1, 'user', '4')", []byte("A"), []byte("A"))
	return b
}

// writeLook writes what a look of a disk read of the attributes, as WriteWalk does at the end of a pass's look.
func writeLook(b *testDB, disk string, names []string, x *XattrLook) {
	b.t.Helper()
	if _, err := WriteWalk(b.t.Context(), b.sql(), disk, 1, &Walk{Names: names, Xattrs: x, Kept: keptOf(b, disk)}); err != nil {
		b.t.Fatal(err)
	}
}

// keptOf keeps the folders of a disk as they are, as a look that found them would.
func keptOf(b *testDB, disk string) map[string]bool {
	kept := map[string]bool{}
	rows, err := b.db.QueryContext(b.t.Context(), "SELECT CAST(lpath AS TEXT) FROM entries WHERE disk_id = ?", disk)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			b.t.Fatal(err)
		}
		kept[p] = true
	}
	if err := rows.Err(); err != nil {
		b.t.Fatal(err)
	}
	return kept
}

func served(b *testDB, disk, path string, folder bool) map[string][]byte {
	b.t.Helper()
	got, err := ViewXattrs(b.t.Context(), b.sql(), disk, path, folder)
	if err != nil {
		b.t.Fatal(err)
	}
	if got == nil {
		return nil
	}
	return got.Attrs
}

func seen(paths ...string) map[string]bool {
	out := map[string]bool{}
	for _, p := range paths {
		out[p] = true
	}
	return out
}

// A look's reads of the user. attributes are written with the walk, and the catalog gives one back only while the copy
// or the folder it read is the one its row holds there: the same inode, and for a file the same change time, as a
// change of an attribute moves it (specs.md §9, §21.2). An empty set is a read too.
func TestTheCatalogGivesAReadOnlyWhileItsCopyIsItsRows(t *testing.T) {
	b := xattrBench(t)
	dos := map[string][]byte{"user.DOSATTRIB": []byte("0x20"), "user.org.netatalk.Metadata": {}}
	writeLook(b, "u1", nil, &XattrLook{Seen: seen("A", "A/a.mkv"), Read: []XattrRead{
		{Path: "A", FileKey: "3", CtimeNS: 50, ReadNS: 5_000_000_000},
		{Path: "A/a.mkv", FileKey: "7", CtimeNS: 100, ReadNS: 5_000_000_000, Attrs: dos},
	}})
	got, err := ViewXattrs(t.Context(), b.sql(), "u1", "A/a.mkv", false)
	if err != nil || got == nil {
		t.Fatalf("no read given: %v", err)
	}
	if !maps.EqualFunc(got.Attrs, dos, func(a, b []byte) bool { return string(a) == string(b) }) || got.Attrs["user.org.netatalk.Metadata"] == nil {
		t.Errorf("the file's read gives %q", got.Attrs)
	}
	if got.CtimeNS != 100 || got.ReadNS != 5_000_000_000 || got.PrecisionNS != 1 {
		t.Errorf("the read says change %d, read %d, precision %d", got.CtimeNS, got.ReadNS, got.PrecisionNS)
	}
	if got := served(b, "u1", "A", true); got == nil || len(got) != 0 {
		t.Errorf("the folder's empty read gives %q", got)
	}
	if got := served(b, "u2", "A/a.mkv", false); got != nil {
		t.Errorf("a disk with no read gives %q", got)
	}
	if got := served(b, "u1", "A", false); got != nil {
		t.Errorf("a folder's read is given as a file's: %q", got)
	}
	known, err := XattrReadsOf(t.Context(), b.sql(), "u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(known) != 2 || known["A/a.mkv"] != (XattrKnown{FileKey: "7", CtimeNS: 100, ReadNS: 5_000_000_000}) || known["A"].FileKey != "3" {
		t.Errorf("the reads known: %v", known)
	}

	// The copy changed since: an operation of Atoll's own records its change time, a look the new one.
	b.exec("UPDATE copies SET ctime_ns = 101 WHERE disk_id = 'u1'")
	if got := served(b, "u1", "A/a.mkv", false); got != nil {
		t.Errorf("a copy changed since its read gives %q", got)
	}
	b.exec("UPDATE copies SET ctime_ns = 100, file_key = '9' WHERE disk_id = 'u1'")
	if got := served(b, "u1", "A/a.mkv", false); got != nil {
		t.Errorf("another inode at the path gives %q", got)
	}
	b.exec("UPDATE copies SET file_key = '7', gone_ns = 5, gone_kind = 'gone' WHERE disk_id = 'u1'")
	if got := served(b, "u1", "A/a.mkv", false); got != nil {
		t.Errorf("a copy a look found gone gives %q", got)
	}
	b.exec("UPDATE entries SET file_key = '5' WHERE disk_id = 'u1'")
	if got := served(b, "u1", "A", true); got != nil {
		t.Errorf("another folder at the path gives %q", got)
	}
}

// Every operation the view journals takes out the reads at its paths, and below them, on every disk, in the
// transaction that journals it: what it does may change them (specs.md §21.2). Another path keeps its reads.
func TestAnOperationOfTheViewTakesTheReadsOfItsPathsOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   ViewOp
		left []string
	}{
		{"an attribute set on the file", ViewOp{Kind: ViewXattr, Disk: "u1", Path: "A/a.mkv", FileKey: "7"}, []string{"u1 A", "u1 AB", "u1 B", "u2 A", "u2 AB", "u2 B"}},
		{"the folder renamed", ViewOp{Kind: ViewRename, Disk: "u1", Path: "A", Path2: "C", Folder: true}, []string{"u1 AB", "u1 B", "u2 AB", "u2 B"}},
		{"a file renamed onto another", ViewOp{Kind: ViewRename, Disk: "u1", Path: "AB", Path2: "B"}, []string{"u1 A", "u1 A/a.mkv", "u2 A", "u2 A/a.mkv"}},
		{"a write", ViewOp{Kind: ViewWrite, Disk: "u2", Path: "B"}, []string{"u1 A", "u1 A/a.mkv", "u1 AB", "u2 A", "u2 A/a.mkv", "u2 AB"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := xattrBench(t)
			for _, d := range []string{"u1", "u2"} {
				var read []XattrRead
				for _, p := range []string{"A", "A/a.mkv", "AB", "B"} {
					read = append(read, XattrRead{Path: p, FileKey: "1", CtimeNS: 1, ReadNS: 1, Attrs: map[string][]byte{"user.x": []byte(p)}})
				}
				writeLook(b, d, nil, &XattrLook{Seen: seen("A", "A/a.mkv", "AB", "B"), Read: read})
			}
			op := tc.op
			op.AtNS = 10
			if err := BeginViewOp(t.Context(), b.sql(), &op); err != nil {
				t.Fatal(err)
			}
			if got := b.text("SELECT group_concat(disk_id || ' ' || CAST(lpath AS TEXT), ',') FROM (SELECT disk_id, lpath FROM xattr_reads ORDER BY disk_id, lpath)"); got != joined(tc.left) {
				t.Errorf("reads left %s, want %s", got, joined(tc.left))
			}
			if got := b.count("SELECT count(*) FROM xattr_values"); got != len(tc.left) {
				t.Errorf("%d values left, want %d", got, len(tc.left))
			}
		})
	}
}

// text gives a query's one text value, "" for NULL.
func (b *testDB) text(query string, args ...any) string {
	b.t.Helper()
	var out sql.NullString
	if err := b.db.QueryRowContext(b.t.Context(), query, args...).Scan(&out); err != nil {
		b.t.Fatal(err)
	}
	return out.String
}

func joined(list []string) string {
	out := ""
	for i, s := range list {
		if i > 0 {
			out += ","
		}
		out += s
	}
	return out
}

// A look keeps no read at a path an operation of the view touched after the look began: it may have read it before
// that operation changed it, and the next look reads it again (specs.md §21.2). The id it began at is the one below
// the first operation planned or held open, the last one with none.
func TestALookKeepsNoReadAtAPathTheViewTouchedSinceItBegan(t *testing.T) {
	b := xattrBench(t)
	settled, err := ViewSettled(t.Context(), b.sql())
	if err != nil || settled != 0 {
		t.Fatalf("no operation settles at %d, %v", settled, err)
	}
	journal := func(v *ViewOp) {
		t.Helper()
		v.AtNS = 10
		if err := BeginViewOp(t.Context(), b.sql(), v); err != nil {
			t.Fatal(err)
		}
	}
	journal(&ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "B", Folder: true})
	first := &ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "C", Folder: true}
	journal(first)
	if err := FinishViewOp(t.Context(), b.sql(), first, OpDone, false, 20); err != nil {
		t.Fatal(err)
	}
	if settled, err = ViewSettled(t.Context(), b.sql()); err != nil || settled != 0 {
		t.Fatalf("the first operation planned leaves %d settled, %v", settled, err)
	}
	b.exec("UPDATE view_ops SET state = 'done'")
	if settled, err = ViewSettled(t.Context(), b.sql()); err != nil || settled != 2 {
		t.Fatalf("every operation done leaves %d settled, %v", settled, err)
	}
	// The look began then; a write of the view at A/a.mkv, and a rename of a folder onto D, came while it read.
	journal(&ViewOp{Kind: ViewWrite, Disk: "u1", Path: "A/a.mkv"})
	journal(&ViewOp{Kind: ViewRename, Disk: "u1", Path: "E", Path2: "D", Folder: true})
	read := func(p, key string) XattrRead {
		return XattrRead{Path: p, FileKey: key, CtimeNS: 100, ReadNS: 5_000_000_000, Attrs: map[string][]byte{"user.x": []byte("1")}}
	}
	writeLook(b, "u1", nil, &XattrLook{Settled: settled, Seen: seen("A", "A/a.mkv", "D", "D/d", "DD"),
		Read: []XattrRead{read("A", "3"), read("A/a.mkv", "7"), read("D", "9"), read("D/d", "10"), read("DD", "11")}})
	if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ',') FROM (SELECT lpath FROM xattr_reads ORDER BY lpath)"); got != "A,DD" {
		t.Errorf("reads kept: %s, want A,DD", got)
	}
}

// A walk of the whole disk keeps the reads of the names it found, read again or not, and takes out the others; a look at
// some names only those at or below them it did not find. With view.xattrs_from_catalog off, a walk of the whole disk
// takes out every read of it, and a look at names leaves them (specs.md §21.2). A disk that goes takes its reads.
func TestALookTakesOutTheReadsOfWhatItDidNotFind(t *testing.T) {
	b := xattrBench(t)
	all := func(disk string) {
		t.Helper()
		var read []XattrRead
		for _, p := range []string{"A", "A/a.mkv", "B", "B/b", "C"} {
			read = append(read, XattrRead{Path: p, FileKey: "1", CtimeNS: 1, ReadNS: 1})
		}
		writeLook(b, disk, nil, &XattrLook{Seen: seen("A", "A/a.mkv", "B", "B/b", "C"), Read: read})
	}
	reads := func(disk string) string {
		return b.text("SELECT group_concat(CAST(lpath AS TEXT), ',') FROM (SELECT lpath FROM xattr_reads WHERE disk_id = ? ORDER BY lpath)", disk)
	}
	all("u1")
	all("u2")
	writeLook(b, "u1", nil, &XattrLook{Seen: seen("A", "B", "C")})
	if got := reads("u1"); got != "A,B,C" {
		t.Errorf("a whole walk kept %s, want A,B,C", got)
	}
	all("u1")
	writeLook(b, "u1", []string{"B"}, &XattrLook{Seen: seen("B")})
	if got := reads("u1"); got != "A,A/a.mkv,B,C" {
		t.Errorf("a look at B kept %s, want A,A/a.mkv,B,C", got)
	}
	writeLook(b, "u1", []string{"A"}, nil)
	if got := reads("u1"); got != "A,A/a.mkv,B,C" {
		t.Errorf("a look at names with the key off kept %s", got)
	}
	writeLook(b, "u1", nil, nil)
	if got := reads("u1"); got != "" {
		t.Errorf("a whole walk with the key off kept %s", got)
	}
	if got := reads("u2"); got != "A,A/a.mkv,B,B/b,C" {
		t.Errorf("another disk's reads: %s", got)
	}
	b.exec("DELETE FROM copies WHERE disk_id = 'u2'")
	b.exec("DELETE FROM entries WHERE disk_id = 'u2'")
	b.exec("DELETE FROM disks WHERE id = 'u2'")
	if got := b.count("SELECT count(*) FROM xattr_reads") + b.count("SELECT count(*) FROM xattr_values"); got != 0 {
		t.Errorf("a disk that went left %d rows", got)
	}
}
