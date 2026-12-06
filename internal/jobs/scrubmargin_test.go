package jobs

import (
	"bytes"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
)

// fileID gives the id of a file by its path.
func (b *bench) fileID(path string) int64 {
	b.t.Helper()
	var id int64
	if err := b.db.QueryRowContext(b.t.Context(), "SELECT id FROM files WHERE lpath = CAST(? AS BLOB)", path).Scan(&id); err != nil {
		b.t.Fatal(err)
	}
	return id
}

// cursorAt writes the cursor of a scrub stopped in a copy, at a chunk, with the look its row has, or another size.
func (b *bench) cursorAt(disk, path string, chunk, sizeOff int64) {
	b.t.Helper()
	c := catalog.ScrubCursor{Disk: disk, FileID: b.fileID(path), Chunk: chunk}
	if err := b.db.QueryRowContext(b.t.Context(), "SELECT size, mtime_ns, ctime_ns FROM copies WHERE disk_id = ? AND file_id = ?", disk, c.FileID).
		Scan(&c.Size, &c.MtimeNS, &c.CtimeNS); err != nil {
		b.t.Fatal(err)
	}
	c.Size += sizeOff
	// The read of the copy began in the slice before, a minute ago (scrub_cursor.began_ns, racy-conflict, specs.md §16).
	c.BeganNS = sql.NullInt64{Int64: b.now - int64(time.Minute), Valid: true}
	if err := catalog.WriteScrubCursor(b.t.Context(), b.db, &c); err != nil {
		b.t.Fatal(err)
	}
}

// cursorOf says where the scrub of a disk stopped: the path of its copy and the chunk, "" when it stopped between two.
func (b *bench) cursorOf(disk string) string {
	b.t.Helper()
	c, resume, err := catalog.ReadScrubCursor(b.t.Context(), b.db, disk)
	if err != nil {
		b.t.Fatal(err)
	}
	if !resume {
		return ""
	}
	return fmt.Sprintf("%s@%d", b.text("SELECT CAST(lpath AS TEXT) FROM files WHERE id = ?", c.FileID), c.Chunk)
}

// twoFilms gives a.mkv and b.mkv, films of three chunks, on t1 and t2, read whole and due for a scrub.
func twoFilms(t *testing.T) (*bench, []byte) {
	t.Helper()
	b := newBenchWith(t, "", "t1", "t2")
	data := film()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", string(data))
		b.write(id, "b.mkv", string(data))
	}
	b.scan(true)
	b.now += int64(month)
	return b, data
}

// logsOf runs fn with the log written to a buffer, and gives what it holds.
func logsOf(fn func()) string {
	var logged bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(old)
	fn()
	return logged.String()
}

// A budget spent to the nanosecond is spent: the corrupt copies left in the root that remain wait for the next scrub
// (specs.md §16).
func TestABudgetSpentToTheNanosecondLeavesTheRest(t *testing.T) {
	b := newBenchWith(t, "[integrity]\nauto_repair = false\n", "t1", "t2")
	for _, name := range []string{"a.mkv", "b.mkv"} {
		b.write("t1", name, healthyFilm)
		b.write("t2", name, healthyFilm)
	}
	b.scan(true)
	b.now += int64(month)
	b.rot("t2", "a.mkv", rottenFilm)
	b.rot("t2", "b.mkv", rottenFilm)
	b.scrub(ScrubOptions{Apply: true})
	b.at["journaled"] = func() { b.now += int64(time.Hour) }
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true, Budget: time.Hour})
	if t2 := diskOf(out, "t2"); !slices.Equal(t2.Again, []string{"a.mkv"}) || !t2.Left {
		t.Fatalf("%+v", *t2)
	}
	if !b.exists("t2", "media/b.mkv") {
		t.Error("b.mkv went too")
	}
}

// A scrub resumes in a copy at the chunk it stopped at only when the copy's row has the look the scrub had of it then:
// another size, the times the same, and the copy is read from its first chunk, which is where it rotted here (specs.md
// §16).
func TestACursorOfAnotherLookReadsTheCopyFromItsStart(t *testing.T) {
	b, data := repairBench(t, "")
	b.rotChunks("t2", "a.mkv", data, 0)
	b.cursorAt("t2", "a.mkv", 1, 1)
	out := b.scrub(ScrubOptions{Apply: true})
	if t2 := diskOf(out, "t2"); !slices.Equal(t2.Corrupt, []string{"a.mkv"}) {
		t.Errorf("%+v", *t2)
	}
}

// A scrub limited to a path leaves the copy another scrub stopped in outside it as it is: not read, and its cursor kept
// for a scrub that reaches it (specs.md §16).
func TestACursorOutsideTheScrubsPathIsLeftAsItIs(t *testing.T) {
	b, data := repairBench(t, "")
	b.rotChunks("t2", "a.mkv", data, 0)
	b.cursorAt("t2", "a.mkv", 1, 0)
	out := b.scrub(ScrubOptions{Apply: true, Under: "x"})
	if t2 := diskOf(out, "t2"); len(t2.Corrupt) != 0 || t2.Read != 0 {
		t.Errorf("%+v", *t2)
	}
	if got := b.cursorOf("t2"); got != "a.mkv@1" {
		t.Errorf("the cursor is %q", got)
	}
}

// A scrub that resumes in a copy goes on with the other copies due, and reads the one it resumed in once (specs.md §16).
func TestAResumedScrubGoesOnWithTheCopiesDue(t *testing.T) {
	b, data := twoFilms(t)
	b.rotChunks("t2", "b.mkv", data, 0)
	b.cursorAt("t2", "a.mkv", 1, 0)
	out := b.scrub(ScrubOptions{Apply: true, Disk: "t2"})
	if t2 := diskOf(out, "t2"); !slices.Equal(t2.Corrupt, []string{"b.mkv"}) || t2.Read != 1 {
		t.Errorf("%+v", *t2)
	}
	if got := b.cursorOf("t2"); got != "" {
		t.Errorf("the cursor is %q", got)
	}
}

// A budget that runs out again in the copy a scrub resumed in leaves the cursor at the chunk it stopped at, there, and
// reads nothing more (specs.md §16).
func TestABudgetThatRunsOutAgainKeepsTheCursorWhereItStopped(t *testing.T) {
	b, _ := twoFilms(t)
	b.cursorAt("t2", "a.mkv", 1, 0)
	armed := true
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if armed && call == "read" && name == "a.mkv" {
			armed = false
			b.now += int64(time.Hour)
		}
		return nil
	}
	out := b.scrub(ScrubOptions{Apply: true, Disk: "t2", Budget: time.Minute})
	if t2 := diskOf(out, "t2"); !t2.Left || t2.Read != 0 {
		t.Errorf("%+v", *t2)
	}
	if got := b.cursorOf("t2"); got != "a.mkv@2" {
		t.Errorf("the cursor is %q", got)
	}
}

// A scrub reads every copy never verified, past the first page of them (specs.md §16).
func TestAScrubPagesThroughCopiesNeverVerified(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2")
	n := scrubPage + 1
	for i := range n {
		b.write("t1", fmt.Sprintf("f%03d", i), "x")
	}
	b.scan(true)
	b.exec("UPDATE copies SET verified_ns = NULL")
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND verified_ns IS NULL"); got != n {
		t.Fatalf("%d copies never verified", got)
	}
	out := b.scrub(ScrubOptions{Apply: true, Disk: "t1"})
	if t1 := diskOf(out, "t1"); t1.Read != int64(n) {
		t.Errorf("%d copies read, want %d", t1.Read, n)
	}
}

// A scrub of healthy copies reads each chunk once: none is taken for read wrong, then right past the cache (specs.md
// §16).
func TestAHealthyScrubReadsEachChunkOnce(t *testing.T) {
	b, _ := repairBench(t, "")
	var out *ScrubOutcome
	logged := logsOf(func() { out = b.scrub(ScrubOptions{Apply: true}) })
	if t2 := diskOf(out, "t2"); t2.Read != 1 || len(t2.Corrupt) != 0 {
		t.Fatalf("%+v", *t2)
	}
	if strings.Contains(logged, "past the cache") || strings.Contains(logged, "cannot be read") {
		t.Errorf("a chunk read twice:\n%s", logged)
	}
}

// A copy that shrinks under the scrub's read is a change, for the next pass: no chunk of it is taken for one that
// cannot be read (specs.md §16).
func TestACopyThatShrinksUnderTheScrubIsAChange(t *testing.T) {
	b, _ := repairBench(t, "")
	armed := true
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if armed && call == "read" && name == "a.mkv" {
			armed = false
			if err := os.Truncate(filepath.Join(b.dirs["t2"], "media", "a.mkv"), 1000); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	var out *ScrubOutcome
	logged := logsOf(func() { out = b.scrub(ScrubOptions{Apply: true, Disk: "t2"}) })
	if armed {
		t.Fatal("the copy on t2 was not read")
	}
	if t2 := diskOf(out, "t2"); !slices.Equal(t2.Changed, []string{"a.mkv"}) || len(t2.Corrupt) != 0 {
		t.Fatalf("%+v", *t2)
	}
	if strings.Contains(logged, "cannot be read") {
		t.Errorf("a chunk taken for unreadable:\n%s", logged)
	}
}

// Every corrupt copy left in the root is taken again, past one that an earlier slice took and one with no healthy copy
// to mend it from, which are left out (specs.md §16).
func TestEachCorruptCopyLeftInTheRootIsTakenAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after func(b *bench) ScrubOptions
	}{
		{"past one taken", func(b *bench) ScrubOptions {
			return ScrubOptions{Taken: map[catalog.CorruptCopy]bool{{FileID: b.fileID("a.mkv"), Disk: "t2"}: true}}
		}},
		{"past one with no healthy copy", func(b *bench) ScrubOptions {
			b.exec("UPDATE copies SET state = 'corrupt' WHERE disk_id = 't1' AND file_id = ?", b.fileID("a.mkv"))
			return ScrubOptions{}
		}},
	} {
		b := newBenchWith(t, "[integrity]\nauto_repair = false\n", "t1", "t2")
		for _, name := range []string{"a.mkv", "b.mkv"} {
			b.write("t1", name, healthyFilm)
			b.write("t2", name, healthyFilm)
		}
		b.scan(true)
		b.now += int64(month)
		b.rot("t2", "a.mkv", rottenFilm)
		b.rot("t2", "b.mkv", rottenFilm)
		b.scrub(ScrubOptions{Apply: true})
		opts := tc.after(b)
		opts.Apply, opts.Quarantine, opts.Disk = true, true, "t2"
		if t2 := diskOf(b.scrub(opts), "t2"); !slices.Equal(t2.Again, []string{"b.mkv"}) || !slices.Equal(t2.Quarantined, []string{"b.mkv"}) {
			t.Errorf("%s: %+v", tc.name, *t2)
		}
	}
}

// A scrub that may not write takes again a corrupt copy left in the root whatever operation is left planned at its
// name: only one that writes leaves it to the reprise (specs.md §16, §17.2).
func TestAScrubThatMayNotWriteTakesAgainACopyWithAnOperationPlanned(t *testing.T) {
	b := rottenOnT2(t, "")
	b.scrub(ScrubOptions{Apply: true})
	b.exec("INSERT INTO ops(disk_id, kind, path, file_key, started_ns, state) VALUES ('t2', 'mkdir', CAST('a.mkv' AS BLOB), '', 1, 'planned')")
	out := b.scrub(ScrubOptions{Quarantine: true, Disk: "t2"})
	if t2 := diskOf(out, "t2"); !slices.Equal(t2.Again, []string{"a.mkv"}) {
		t.Errorf("%+v", *t2)
	}
}

// corruptOnTwo gives a film on t1, t2 and t3, rotten on t1 and t2, found corrupt and left in the root on t1, and on t2
// too when left is true.
func corruptOnTwo(t *testing.T, left bool) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nreplicas = 2\n", "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a.mkv", healthyFilm)
	}
	b.scan(true)
	b.now += int64(month)
	b.rot("t1", "a.mkv", rottenFilm)
	if left {
		b.rot("t2", "a.mkv", rottenFilm)
	}
	b.scrub(ScrubOptions{Apply: true})
	if !left {
		// Due again, for the next scrub to find it.
		b.rot("t2", "a.mkv", rottenFilm)
		b.now += int64(month)
	}
	return b
}

// The scrub of one disk mends its own corrupt copy, never another disk's, whether it takes it again or finds it, and
// whether it repairs it or, its repair failing, moves it to the trash (specs.md §16, §16.1).
func TestAScrubOfOneDiskMendsItsOwnCorruptCopy(t *testing.T) {
	b := corruptOnTwo(t, true)
	if t2 := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true, Disk: "t2"}), "t2"); !slices.Equal(t2.Repaired, []string{"a.mkv"}) {
		t.Fatalf("taken again: %+v", *t2)
	}
	if b.read("t2", "a.mkv") != healthyFilm || b.read("t1", "a.mkv") != rottenFilm {
		t.Error("taken again: another disk's copy mended")
	}

	b = corruptOnTwo(t, false)
	b.tops[b.dirs["t2"]] = func(top fsx.Dir) fsx.Dir { return &refusedWrites{Dir: top} }
	if t2 := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true, Disk: "t2"}), "t2"); !slices.Equal(t2.Quarantined, []string{"a.mkv"}) {
		t.Fatalf("found: %+v", *t2)
	}
	if b.exists("t2", "media/a.mkv") || !b.exists("t1", "media/a.mkv") {
		t.Error("found: another disk's copy moved to the trash")
	}
}

// A corrupt copy a repair cannot mend goes to the trash on the first disk too (specs.md §16).
func TestTheCopyOfTheFirstDiskARepairCannotMendIsQuarantined(t *testing.T) {
	b, data := repairBench(t, "")
	b.rotChunks("t1", "a.mkv", data, 1)
	b.tops[b.dirs["t1"]] = func(top fsx.Dir) fsx.Dir { return &refusedWrites{Dir: top} }
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	if t1 := diskOf(out, "t1"); !slices.Equal(t1.Quarantined, []string{"a.mkv"}) || len(t1.Kept) != 0 {
		t.Fatalf("%+v", *t1)
	}
	if b.exists("t1", "media/a.mkv") {
		t.Error("the copy a repair could not mend is still in media/")
	}
}

// A disk lost while a corrupt copy taken again is mended ends its scrub there: the next copy left in the root is not
// taken (specs.md §16).
func TestADiskLostWhileACopyIsMendedEndsItsScrub(t *testing.T) {
	b, data := twoFilms(t)
	b.rotChunks("t2", "a.mkv", data, 1)
	b.rotChunks("t2", "b.mkv", data, 1)
	b.scrub(ScrubOptions{Apply: true})
	b.at["chunks-saved"] = func() {
		b.gone[b.dirs["t2"]] = true
		b.fail[b.dirs["t2"]] = func(string, string) error { return syscall.EIO }
	}
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true, Disk: "t2"})
	if t2 := diskOf(out, "t2"); !slices.Equal(t2.Again, []string{"a.mkv"}) || !out.Partial {
		t.Errorf("%+v, partial %v", *t2, out.Partial)
	}
}

// A disk that goes between the start of a scrub and its own turn is not scrubbed, nothing of it read: the scrub is
// partial (specs.md §10, §16).
func TestADiskThatGoesBeforeItsTurnIsNotScrubbed(t *testing.T) {
	b, _ := repairBench(t, "")
	armed := true
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if armed && call == "read" && name == "a.mkv" {
			armed = false
			b.gone[b.dirs["t2"]] = true
		}
		return nil
	}
	out := b.scrub(ScrubOptions{Apply: true})
	if armed {
		t.Fatal("t1 was not read")
	}
	if t2 := diskOf(out, "t2"); t2.Scrubbed || t2.Read != 0 || !out.Partial {
		t.Errorf("%+v, partial %v", *t2, out.Partial)
	}
}

// A copy found corrupt that someone changed before its repair, to another version of the same size, is a conflict,
// every version kept: never repaired over (specs.md §16.1).
func TestACopyChangedBeforeItsRepairIsAConflict(t *testing.T) {
	b, data := repairBench(t, "[defaults]\nsettle = \"0s\"\n")
	b.rotChunks("t2", "a.mkv", data, 1)
	other := bytes.Clone(data)
	other[0] ^= 0xff
	armed := true
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if armed && call == "read" && name == "a.mkv" {
			armed = false
			b.changeAgain("t2", "a.mkv", string(other))
		}
		return nil
	}
	b.now = time.Now().UnixNano() + int64(time.Hour)
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true, Disk: "t2"})
	if armed {
		t.Fatal("the healthy copy was not read")
	}
	if t2 := diskOf(out, "t2"); !slices.Equal(t2.Conflict, []string{"a.mkv"}) || len(t2.Repaired) != 0 {
		t.Fatalf("%+v", *t2)
	}
	if b.read("t2", "a.mkv") != string(other) {
		t.Error("the other version was written over")
	}
}
