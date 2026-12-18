package alerts

import (
	"database/sql"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/jobs"
)

// newCatalog makes a catalog, with files in a state for each path given.
func newCatalog(t *testing.T, files map[string]string) *sql.DB {
	t.Helper()
	file := filepath.Join(t.TempDir(), "catalog.db")
	if _, err := catalog.Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	db, err := catalog.OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for path, state := range files {
		mode := "deferred"
		if state == "unprotected" {
			mode = "manual"
		}
		if _, err := db.ExecContext(t.Context(), `INSERT INTO files(lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
			VALUES (?, 0, 0, 1, ?, ?, 0, 0)`, []byte(path), mode, state); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// Each condition holds once, with its count, in key order; what is fine holds nothing (specs.md §23).
func TestHoldings(t *testing.T) {
	f := &Facts{
		Disks: []jobs.DiskLine{
			{ID: "t1", Verdict: disks.Verdict{State: disks.Missing}}, {ID: "t2", Verdict: disks.Verdict{State: disks.Readonly}},
			{ID: "t3", Verdict: disks.Verdict{State: disks.Online}, Walked: true, Refused: 2, RefusedFirst: []string{"p", "q"}, TooLong: 4,
				TooLongFirst: []string{"x/y"}},
			// What a walk that did not end found says nothing.
			{ID: "t8", Verdict: disks.Verdict{State: disks.Online}, Refused: 5, TooLong: 2},
			{ID: "t9", Verdict: disks.Verdict{State: disks.Online}, Walked: true},
			// A walk that ended with nothing out of reach says nothing either.
			{ID: "t0", Verdict: disks.Verdict{State: disks.Online}, Walked: true},
		},
		// The files a read could not open count with the names a walk could not reach, on a disk that was walked.
		Unopened: map[string][]string{"t3": {"r", "s", "t"}, "t8": {"z"}, "t9": {"y"}},
		Guards: []jobs.GuardLine{
			{Disk: "t3", Kind: jobs.GuardDeletions, Count: 40}, {Disk: "t3", Kind: jobs.GuardModifications, Count: 7},
			{Disk: "t3", Kind: jobs.GuardDeletions, Count: 41},
		},
		Refused:   Refused{Count: 2, First: []string{"a", "b"}},
		Files:     &catalog.FileAlerts{ByState: map[string]int64{"corrupt": 3, "conflict": 0, "name-collision": 1}, Manual: 1},
		Used:      91,
		Capacity:  100,
		TrashFull: []TrashFull{{ID: "t3", Used: 6, Capacity: 100}},
		Dirty:     []string{"t7"},
		Disagree:  []NamesDisagree{{ID: "t8", Ops: 2}},
		Unnamed:   []UnnamedLinks{{ID: "t9", Links: 3}},
		Shared:    []SharedDevice{{ID: "t5", Disks: []SharedDisk{{ID: "t5", Device: "sda"}, {ID: "t6", Device: "sda"}}}},
		Foreign:   []ForeignWorkdir{{ID: "t3", Path: "/mnt/t3/Atoll", UID: 1000, Want: 997}},
		// Versions a modification replaced, purged for room before their retention ended (specs.md §17).
		Versions: []VersionsPurged{{ID: "t2", Paths: Refused{Count: 12, First: []string{"a"}}}, {ID: "t4"}},
		Smart: []SmartLine{
			{ID: "t4", SmartRecord: disks.SmartRecord{Smart: disks.Smart{Failing: true, Reallocated: 8, Pending: 2}}},
			{ID: "t5", SmartRecord: disks.SmartRecord{Smart: disks.Smart{Temperature: 50}}},
			{ID: "t6", SmartRecord: disks.SmartRecord{Smart: disks.Smart{Reallocated: 3}}},
		},
	}
	var got []string
	for _, h := range Holdings(f) {
		got = append(got, fmt.Sprintf("%s=%d", h.Key, h.Count))
	}
	want := []string{"branch-path-too-long:t3=4", "disk-missing:t1=1", "disk-readonly:t2=1", "files-corrupt=3", "files-name-collision=1", "guard-deletions:t3=1",
		"guard-modifications:t3=1", "link-unnamed:t9=3", "manual-waiting=1", "name-refused=2", "no-access:t3=5", "no-access:t9=1", "ntfs-dirty:t7=1", "ntfs-names:t8=2", "pool-full=1", "shared-device:t5=1", "smart-failing:t4=1",
		"smart-sectors:t4=10", "smart-sectors:t6=3", "trash-full:t3=1", "versions-purged:t2=12", "workdir-owner:t3=1"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if h := Holdings(&Facts{Files: &catalog.FileAlerts{ByState: map[string]int64{}}}); len(h) != 0 {
		t.Errorf("all fine: %+v", h)
	}
}

// Gather counts the files behind the alerts, and the space of the data disks that hold their files now: not a
// missing, failed or cache disk, nor one whose capacity no check read (specs.md §23).
func TestGather(t *testing.T) {
	db := newCatalog(t, map[string]string{"c/1": "corrupt", "c/2": "corrupt", "m/1": "unprotected", "ok": "ok"})
	disk := func(id string, position int, role, state string, capacity, free int64) catalog.Disk {
		return catalog.Disk{ID: id, UUID: "u-" + id, FS: "ext4", Mount: "/mnt/" + id, Root: "media", Workdir: "Atoll", Role: role,
			Position: position, State: state, Seen: capacity > 0, Capacity: capacity, Free: free}
	}
	list := []catalog.Disk{
		disk("a", 0, "data", "online", 100, 10), disk("b", 1, "data", "readonly", 100, 0), disk("c", 2, "data", "standby", 100, 50),
		disk("d", 3, "data", "draining", 100, 50), disk("e", 4, "data", "missing", 1000, 0), disk("f", 5, "data", "failed", 1000, 0),
		disk("g", 6, "cache", "online", 1000, 0), disk("h", 7, "data", "online", 0, 0),
	}
	if err := catalog.SyncDisks(t.Context(), db, list); err != nil {
		t.Fatal(err)
	}
	// The physical disks a start found each on: a, c and f meet on sda, c and f through sdb too; b and h are alone.
	for id, physical := range map[string][]string{"a": {"sda"}, "b": {"sdc"}, "c": {"sda", "sdb"}, "f": {"sdb"}, "h": {"sdh"}} {
		if err := catalog.SetDevice(t.Context(), db, id, physical); err != nil {
			t.Fatal(err)
		}
	}
	// The last reading of SMART of each disk that has one, but a failed disk's, and one that does not decode.
	for id, reading := range map[string]string{"a": `{"read_ns":7,"failing":false,"reallocated":8,"pending":0,"uncorrectable":0,"temperature":41}`,
		"e": `{"read_ns":6,"failing":true,"reallocated":0,"pending":0,"uncorrectable":0,"temperature":0}`, "f": `{"read_ns":5,"failing":true}`,
		"b": `{"failing":"yes"}`} {
		if err := catalog.SetSmart(t.Context(), db, id, []byte(reading)); err != nil {
			t.Fatal(err)
		}
	}
	c, err := config.Parse([]byte("pool_id = \"p\"\ncatalog = \"/srv/catalog.db\"\n[view]\nmount = \"/srv/pool\"\n[defaults]\nmanual_alert_after = \"1h\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	const hour = int64(3600e9)
	outcome := &jobs.Outcome{Disks: []jobs.DiskLine{{ID: "e"}}, Guards: []jobs.GuardLine{{Disk: "a", Kind: jobs.GuardDeletions}}}
	f, err := Gather(t.Context(), db, c, 2*hour, outcome, &Refused{Count: 3, First: []string{"x"}})
	if err != nil {
		t.Fatal(err)
	}
	if f.Used != 290 || f.Capacity != 400 || f.SeenByNS != hour || f.ManualAfter != "1h" || f.Files.ByState["corrupt"] != 2 || f.Files.Manual != 1 ||
		f.Refused.Count != 3 || len(f.Disks) != 1 || len(f.Guards) != 1 || f.MaxSize != "5%" || f.Retention != "30d" || len(f.TrashFull) != 0 {
		t.Errorf("%+v, files %+v", f, f.Files)
	}
	smart := []SmartLine{{ID: "a", SmartRecord: disks.SmartRecord{ReadNS: 7, Smart: disks.Smart{Reallocated: 8, Temperature: 41}}},
		{ID: "e", SmartRecord: disks.SmartRecord{ReadNS: 6, Smart: disks.Smart{Failing: true}}}}
	if !slices.Equal(f.Smart, smart) {
		t.Errorf("SMART %+v", f.Smart)
	}
	if shared := []SharedDevice{{ID: "a", Disks: []SharedDisk{{"a", "sda"}, {"c", "sda,sdb"}, {"f", "sdb"}}}}; !reflect.DeepEqual(f.Shared, shared) {
		t.Errorf("shared %+v", f.Shared)
	}
	// Seen an hour ago at most: not waiting yet.
	if f, _ := Gather(t.Context(), db, c, hour-1, outcome, &Refused{}); f.Files.Manual != 0 {
		t.Errorf("waiting too soon: %+v", f.Files)
	}
}

// A trash is full past trash.max_size of its disk's capacity, counted on the entries whose operation is done, on the
// disks that hold their files now, whatever their role; a disk whose capacity no check read never is (specs.md §17, §23).
func TestGatherTrashFull(t *testing.T) {
	db := newCatalog(t, nil)
	disk := func(id string, position int, role, state string, capacity int64) catalog.Disk {
		return catalog.Disk{ID: id, UUID: "u-" + id, FS: "ext4", Mount: "/mnt/" + id, Root: "media", Workdir: "Atoll", Role: role,
			Position: position, State: state, Seen: capacity > 0, Capacity: capacity, Free: 0}
	}
	list := []catalog.Disk{
		disk("a", 0, "data", "online", 100), disk("b", 1, "data", "readonly", 100), disk("c", 2, "cache", "standby", 100),
		disk("d", 3, "data", "missing", 100), disk("e", 4, "data", "online", 0), disk("f", 5, "data", "draining", 1000),
	}
	if err := catalog.SyncDisks(t.Context(), db, list); err != nil {
		t.Fatal(err)
	}
	entry := func(disk, state string, size any) {
		t.Helper()
		res, err := db.ExecContext(t.Context(), "INSERT INTO ops(disk_id, kind, path, path2, started_ns, state) VALUES (?, 'trash', x'61', x'62', 0, ?)", disk, state)
		if err != nil {
			t.Fatal(err)
		}
		op, _ := res.LastInsertId()
		if _, err := db.ExecContext(t.Context(), `INSERT INTO trash(lpath, disk_id, trash_path, op_id, size, reason, deleted_ns, expires_ns)
			VALUES (x'61', ?, x'62', ?, ?, 'deleted', 0, 0)`, disk, op, size); err != nil {
			t.Fatal(err)
		}
	}
	entry("a", "done", 4)
	entry("a", "done", 2) // a: 6 of 100, past 5 %
	entry("a", "planned", 90)
	entry("b", "done", 5) // b: at 5 %, not past it
	entry("c", "done", 7) // c: a cache disk's trash counts too
	entry("d", "done", 50)
	entry("e", "done", 50)
	entry("f", "done", nil)
	entry("f", "done", 51) // f: 51 of 1000, past 5 %
	c, err := config.Parse([]byte("pool_id = \"p\"\ncatalog = \"/srv/catalog.db\"\n[view]\nmount = \"/srv/pool\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Gather(t.Context(), db, c, 0, &jobs.Outcome{}, &Refused{})
	if err != nil {
		t.Fatal(err)
	}
	want := []TrashFull{{ID: "a", Used: 6, Capacity: 100}, {ID: "c", Used: 7, Capacity: 100}, {ID: "f", Used: 51, Capacity: 1000}}
	if !slices.Equal(f.TrashFull, want) || f.MaxSize != "5%" {
		t.Errorf("%+v, %q", f.TrashFull, f.MaxSize)
	}
	m, err := Describe(t.Context(), db, f, Holding{Key: KeyTrashFull + "f", Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Atoll: the trash of disk f is full" || !strings.Contains(m.Body, "holds 51 bytes, more than trash.max_size (5%) of its 1000 bytes") ||
		m.Priority != priorityDefault {
		t.Errorf("%+v", m)
	}
}

// The pool is full past 90 % of its capacity, never at it, and with no capacity known it is not.
func TestPoolFull(t *testing.T) {
	for _, tc := range []struct {
		used, capacity int64
		want           bool
	}{
		{0, 0, false}, {5, 0, false}, {90, 100, false}, {91, 100, true}, {9, 10, false}, {10, 10, true},
		{6, 7, false}, {7, 7, true}, {899, 999, false}, {900, 999, true},
		{math.MaxInt64 / 10 * 9, math.MaxInt64, false}, {math.MaxInt64, math.MaxInt64, true},
	} {
		if got := poolFull(tc.used, tc.capacity); got != tc.want {
			t.Errorf("%d of %d: %v", tc.used, tc.capacity, got)
		}
	}
}

// Refused keeps the first ten names in byte order, each once, and counts every refusal.
func TestRefusedAdd(t *testing.T) {
	var r Refused
	for _, p := range []string{"m", "c", "x", "a", "c", "b", "z", "e", "d", "f", "g", "h", "i", "j", "0"} {
		r.Add(p)
	}
	if r.Count != 15 || !slices.Equal(r.First, []string{"0", "a", "b", "c", "d", "e", "f", "g", "h", "i"}) {
		t.Errorf("%+v", r)
	}
}

// An alert stops naming paths at the first that would take its text past maxBody, and counts it among the rest.
func TestListFits(t *testing.T) {
	long, longer := strings.Repeat("a", 3000), strings.Repeat("b", 1000)
	got := list("first line", []string{long, longer, "c"}, 5)
	if got != "first line\n"+long+"\nand 4 more" {
		t.Errorf("%d bytes: %.40q…", len(got), got)
	}
	if got := list("first line", []string{strings.Repeat("z", maxBody)}, 1); got != "first line\nand 1 more" {
		t.Errorf("%.40q", got)
	}
	// Room is kept for the last lines: a path that would leave less than 100 bytes is not named.
	if got := list("first line", []string{strings.Repeat("y", 3950)}, 1); got != "first line\nand 1 more" {
		t.Errorf("%.40q", got)
	}
	if got := list("first line", []string{"a", "b"}, 2); got != "first line\na\nb" {
		t.Errorf("%q", got)
	}
	// To the byte: a path that leaves 100 bytes is named, one a byte longer is not.
	fits := strings.Repeat("x", maxBody-100-len("first line")-1)
	if got := list("first line", []string{fits}, 1); got != "first line\n"+fits {
		t.Errorf("%d bytes: %.40q…", len(got), got)
	}
	if got := list("first line", []string{fits + "x"}, 1); got != "first line\nand 1 more" {
		t.Errorf("%d bytes: %.40q…", len(got), got)
	}
}

// An alert writes a path as the human output does (specs.md §23, §25): in base64 when it is not UTF-8, or holds a
// control character, or a format character, U+202E RIGHT-TO-LEFT OVERRIDE and the zero-width characters among them,
// which would make it read as another name in a mail or on a phone (G16).
func TestShown(t *testing.T) {
	for p, want := range map[string]string{
		"films/été.mkv":                    "films/été.mkv",
		"a\nb":                             "(base64) YQpi",
		"\xff":                             "(base64) /w==",
		"a\x7fb":                           "(base64) YX9i",
		"Films/Trailer\xe2\x80\xaevkm.exe": "(base64) RmlsbXMvVHJhaWxlcuKArnZrbS5leGU=",
		"a\xe2\x81\xa6b":                   "(base64) YeKBpmI=",
		"a\xe2\x80\x8bb":                   "(base64) YeKAi2I=",
		"a\xe2\x80\xa8b":                   "a\xe2\x80\xa8b",
	} {
		if got := Shown(p); got != want {
			t.Errorf("%q: %q", p, got)
		}
	}
	body := list("first line", []string{"Films/Trailer\xe2\x80\xaevkm.exe"}, 1)
	if want := "first line\n(base64) RmlsbXMvVHJhaWxlcuKArnZrbS5leGU="; body != want {
		t.Errorf("%q, want %q", body, want)
	}
}

// What each alert says: its title, its priority, and the files it names, ten at most, in byte order.
func TestDescribe(t *testing.T) {
	files := map[string]string{"a/conflict": "conflict", "m/x": "unprotected"}
	for i := range 12 {
		files[fmt.Sprintf("c/%02d", 11-i)] = "corrupt"
	}
	db := newCatalog(t, files)
	f := &Facts{
		Disks: []jobs.DiskLine{{ID: "t1", Verdict: disks.Verdict{State: disks.Missing, Message: "nothing is mounted there"}},
			{ID: "t2", Verdict: disks.Verdict{State: disks.Readonly}, Walked: true, Refused: 12, RefusedFirst: []string{"alice", "bob/mnt"}},
			{ID: "t7", Verdict: disks.Verdict{State: disks.Online}, Walked: true, Refused: 1, RefusedFirst: []string{"carol"}},
			{ID: "t9", Verdict: disks.Verdict{State: disks.Online}, Walked: true, TooLong: 12, TooLongFirst: []string{"deep/a", "deep/b\xff"}}},
		Unopened: map[string][]string{"t7": {"bob.mkv", "dave.mkv"}},
		Foreign:  []ForeignWorkdir{{ID: "t2", Path: "/mnt/t2/Atoll/links", UID: 1000, Want: 997}},
		Guards: []jobs.GuardLine{{Disk: "t1", Kind: jobs.GuardDeletions, Count: 40}, {Disk: "t2", Kind: jobs.GuardModifications, Count: 7},
			{Disk: "t3", Kind: jobs.GuardModifications, Count: 1000, Window: jobs.WindowDay}},
		Refused:  Refused{Count: 1, First: []string{"bad\xff"}},
		Used:     95,
		Capacity: 100,
		SeenByNS: 10, ManualAfter: "7d",
		UPSUnreachable: "eaton@localhost",
		Shared: []SharedDevice{{ID: "t2", Disks: []SharedDisk{{"t2", "sda"}, {"t3", "sda,sdb"}, {"t4", "sdb"}}},
			{ID: "t6", Disks: []SharedDisk{{"t6", "sdc"}, {"t7", "sdc"}}}},
		MaxSize: "5%", Retention: "30d",
		Versions: []VersionsPurged{{ID: "t3", Paths: Refused{Count: 12, First: []string{"Films/a.mkv", "Films/b\xff.mkv"}}}, {ID: "t4", Paths: Refused{Count: 1, First: []string{"x"}}}},
		Smart: []SmartLine{
			{ID: "t3", SmartRecord: disks.SmartRecord{Smart: disks.Smart{Failing: true, Reallocated: 8, Pending: 2, Uncorrectable: 1, Temperature: 52}}},
			{ID: "t4", SmartRecord: disks.SmartRecord{Smart: disks.Smart{Reallocated: 3}}},
			{ID: "t5", SmartRecord: disks.SmartRecord{Smart: disks.Smart{Failing: true}}},
			{ID: "t8", SmartRecord: disks.SmartRecord{Smart: disks.Smart{Pending: 1}}},
		},
	}
	for _, tc := range []struct {
		key      string
		count    int64
		title    string
		priority int
		body     []string
	}{
		{"disk-missing:t1", 1, "Atoll: disk t1 is missing", 4, []string{"missing: nothing is mounted there."}},
		{"disk-readonly:t2", 1, "Atoll: disk t2 is read-only", 3, []string{"read-only."}},
		{"guard-deletions:t1", 1, "Atoll: the mass-deletion guard of disk t1 tripped", 4, []string{"deletions it found on disk t1 (40)", "atoll guard list"}},
		{"guard-modifications:t2", 1, "Atoll: the mass-modification guard of disk t2 tripped", 4, []string{"modifications it found on disk t2 (7)"}},
		// Tripped on what its day counted, modifies.day_guard (specs.md §15.6).
		{"guard-modifications:t3", 1, "Atoll: the mass-modification guard of disk t3 tripped on what a day changed", 4, []string{
			"modifications it found on disk t3 (1000 within a day)", "atoll guard list"}},
		{"files-corrupt", 12, "Atoll: 12 corrupt files", 4, []string{"\nc/00\nc/01\n", "\nc/09\nand 2 more"}},
		{"files-conflict", 1, "Atoll: 1 conflict file", 3, []string{"\na/conflict"}},
		{"manual-waiting", 1, "Atoll: 1 file in manual mode left unprotected", 3, []string{"more than 7d", "\nm/x"}},
		{"files-unavailable", 2, "Atoll: 2 unavailable files", 4, []string{"\nand 2 more"}},
		{"files-name-incompatible", 2, "Atoll: 2 name-incompatible files", 3, []string{"\nand 2 more"}},
		{"pool-full", 1, "Atoll: the pool is 95 % full", 3, []string{"95 of their 100 bytes"}},
		{"name-refused", 1, "Atoll: a driver refused 1 name", 3, []string{"\n(base64) YmFk/w=="}},
		{"smart-failing:t3", 1, "Atoll: disk t3 is failing", 4, []string{
			"The disk t3 failed its own SMART health check, with 8 sectors moved, 2 waiting to move and 1 it could not read, at 52 °C. Move",
			"atoll disk remove t3 --evacuate --dry-run"}},
		{"smart-failing:t5", 1, "Atoll: disk t5 is failing", 4, []string{"The disk t5 failed its own SMART health check. Move"}},
		{"smart-sectors:t3", 11, "Atoll: disk t3 has 11 bad sectors", 4, []string{"the disk t3 moved 8 sectors, waits to move 2 and could not read 1, at 52 °C. A count"}},
		{"smart-sectors:t4", 3, "Atoll: disk t4 has 3 bad sectors", 3, []string{"the disk t4 moved 3 sectors, waits to move 0 and could not read 0. A count",
			"atoll disk remove t4 --evacuate --dry-run"}},
		{"smart-sectors:t4", 1, "Atoll: disk t4 has 1 bad sector", 3, nil},
		// A sector waiting to move alone is a disk losing data now, as one it could not read.
		{"smart-sectors:t8", 1, "Atoll: disk t8 has 1 bad sector", 4, []string{"waits to move 1 and could not read 0"}},
		{"ntfs-dirty:t6", 1, "Atoll: the NTFS volume of disk t6 is marked dirty", 4, []string{"The disk t6 is missing", "chkdsk /f on Windows"}},
		// A volume whose names and records disagree, as ntfs3 leaves it when a device fails during a move (specs.md §17.2).
		{"ntfs-names:t2", 2, "Atoll: the NTFS volume of disk t2 needs a repair", 4, []string{"2 operations on disk t2 stay planned",
			"chkdsk /f on Windows"}},
		// A link of the guard whose data nothing names (specs.md §17).
		{"link-unnamed:t2", 3, "Atoll: 3 links of disk t2 hold data nothing names", 3, []string{"Atoll/links", "nothing is removed"}},
		// Disks a start found on one physical disk (specs.md §10, R-06).
		{"shared-device:t2", 1, "Atoll: disks t2, t3 and t4 share a physical disk", 4, []string{"The disks t2 (sda), t3 (sda, sdb) and t4 (sdb) live on one",
			"goes on writing", "atoll disk remove t4 --evacuate --dry-run"}},
		{"shared-device:t6", 1, "Atoll: disks t6 and t7 share a physical disk", 4, []string{"The disks t6 (sdc) and t7 (sdc) live on one",
			"atoll disk remove t7 --evacuate --dry-run"}},
		{"no-access:t2", 12, "Atoll: 12 names of disk t2 refuse the account Atoll runs as", 3, []string{"\nalice\nbob/mnt\nand 10 more",
			"nothing there is copied or verified"}},
		{"no-access:t2", 1, "Atoll: 1 name of disk t2 refuses the account Atoll runs as", 3, nil},
		// The names of both, in byte order: what a walk could not reach, and the files a read could not open.
		{"no-access:t7", 3, "Atoll: 3 names of disk t7 refuse the account Atoll runs as", 3, []string{"\nbob.mkv\ncarol\ndave.mkv", "or a read could not open them"}},
		// Names past the limit of a mergerfs branch, which a walk does not read (specs.md §15.8).
		{"branch-path-too-long:t9", 12, "Atoll: 12 names of disk t9 are past the limit of its mergerfs branch", 3, []string{
			"\ndeep/a\n(base64) ZGVlcC9i/w==\nand 10 more", "mergerfs cannot present", "no copy of that disk is taken for deleted"}},
		{"branch-path-too-long:t9", 1, "Atoll: 1 name of disk t9 is past the limit of its mergerfs branch", 3, nil},
		// Versions a modification replaced, purged for room before their retention ended (specs.md §17).
		{"versions-purged:t3", 12, "Atoll: the trash of disk t3 purged 12 versions of files before their time", 4, []string{
			"trash.max_size (5%)", "before their 30d", "those versions are lost", "\nFilms/a.mkv\n(base64) RmlsbXMvYv8ubWt2\nand 10 more"}},
		{"versions-purged:t4", 1, "Atoll: the trash of disk t4 purged 1 version of a file before its time", 4, []string{"\nx"}},
		// The UPS the daemon reads, silent for 15 s or more (specs.md §20, §23).
		{"ups-unreachable", 1, "Atoll: the UPS cannot be read", 3, []string{"NUT has said nothing of the UPS eaton@localhost for 15 s or more",
			"upsc eaton@localhost ups.status"}},
		{"workdir-owner:t2", 1, "Atoll: a folder Atoll works in on disk t2 belongs to another account", 3, []string{
			"The folder /mnt/t2/Atoll/links, which Atoll works in on disk t2, belongs to the account 1000", "chown -R 997 /mnt/t2/Atoll/links"}},
	} {
		m, err := Describe(t.Context(), db, f, Holding{Key: tc.key, Count: tc.count})
		if err != nil {
			t.Errorf("%s: %v", tc.key, err)
			continue
		}
		if m.Key != tc.key || m.Title != tc.title || m.Priority != tc.priority {
			t.Errorf("%s: %+v", tc.key, m)
		}
		for _, part := range tc.body {
			if !strings.Contains(m.Body, part) {
				t.Errorf("%s: %q lacks %q", tc.key, m.Body, part)
			}
		}
	}
	if strings.Count(mustDescribe(t, db, f, "files-corrupt", 12).Body, "\nc/") != FirstN {
		t.Error("not ten paths")
	}
	if _, err := Describe(t.Context(), db, f, Holding{Key: "nothing", Count: 1}); err == nil {
		t.Error("an unknown key")
	}
}

func mustDescribe(t *testing.T, db *sql.DB, f *Facts, key string, count int64) *Message {
	t.Helper()
	m, err := Describe(t.Context(), db, f, Holding{Key: key, Count: count})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// What did not go of what a pass left to send is kept for another try, and the wait before it doubles from 5 minutes
// to an hour (specs.md §23).
func TestUnsentAndRetryAfter(t *testing.T) {
	due := &Due{Messages: []*Message{{Key: "a"}, {Key: "b"}, {Key: "c"}}, RemindNS: 7}
	left := due.Unsent([]string{"b"})
	if len(left.Messages) != 2 || left.Messages[0].Key != "a" || left.Messages[1].Key != "c" || left.RemindNS != 7 || len(due.Messages) != 3 {
		t.Errorf("%+v", left)
	}
	for tries, want := range map[int]time.Duration{0: 5 * time.Minute, 1: 5 * time.Minute, 2: 10 * time.Minute, 3: 20 * time.Minute, 4: 40 * time.Minute,
		5: time.Hour, 6: time.Hour, 1000: time.Hour} {
		if got := RetryAfter(tries); got != want {
			t.Errorf("after %d tries: %v, want %v", tries, got, want)
		}
	}
}
