package jobs

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
)

// birthlessDir gives no creation time, as a filesystem or driver that exposes none (specs.md §7): what the field holds
// then is no time.
type birthlessDir struct{ fsx.Dir }

func (d *birthlessDir) Unwrap() fsx.Dir { return d.Dir }

func birthless(st fsx.Stat, err error) (fsx.Stat, error) {
	st.HasBirth = false
	return st, err //nolint:wrapcheck // a test double
}

func (d *birthlessDir) Info() (fsx.Stat, error) { return birthless(d.Dir.Info()) }

func (d *birthlessDir) Stat(name string) (fsx.Stat, error) { return birthless(d.Dir.Stat(name)) }

func (d *birthlessDir) OpenDir(name string) (fsx.Dir, error) {
	sub, err := d.Dir.OpenDir(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return &birthlessDir{Dir: sub}, nil
}

// realClock moves the bench's clock on to the real one, when it is behind it: the view's clock is then the disks' own,
// as the daemon's is, so that a creation time a disk gives is before what the view journals next, and the journal
// tells a folder made since from one made before ("born-after", flaw 47). Behind it, every folder the test made reads as
// born after the view's renames. A test calls it before it makes anything, so that no time the bench recorded lies
// months behind the next one.
func (b *bench) realClock() {
	b.now = max(b.now, time.Now().UnixNano())
}

// statOf gives what a look at a name below a disk's root finds.
func (b *bench) statOf(id, path string) fsx.Stat {
	b.t.Helper()
	dir, err := fsx.OpenDir(filepath.Join(b.dirs[id], "media", filepath.Dir(path)))
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	st, err := dir.Stat(filepath.Base(path))
	if err != nil {
		b.t.Fatal(err)
	}
	return st
}

// waitPast waits until a folder made next is born after a time in nanoseconds: the kernel stamps a creation time with
// its coarse clock, up to a tick behind the one time.Now reads.
func waitPast(at int64) {
	for time.Now().UnixNano() <= at+100_000_000 {
		time.Sleep(10 * time.Millisecond)
	}
}

// birthOf gives the creation time of a folder below a disk's root, in nanoseconds, skipping the test where the
// filesystem gives none.
func (b *bench) birthOf(id, path string) int64 {
	b.t.Helper()
	st := b.statOf(id, path)
	if !st.HasBirth {
		b.t.Skip("the filesystem gives no creation time")
	}
	return st.Birth.Sec*1_000_000_000 + st.Birth.Nsec
}

// Flaw 47 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-06, "born-after": Shows/D
// holds a file on t1, and on t2 nothing; the view renames it to Shows/E with no handle on t2, which it never keys
// (catalog.KeyViewHolder), made on t1 alone; then a user removes t2's folder directly and makes another, empty, at
// Shows/D, before a pass walked t2. That folder, born after the rename was journaled, is a user's, and stays at
// Shows/D. Before, with no key for t2, the pass read it as the folder t2 missed, and took it to Shows/E. Nothing was
// lost.
func TestAFolderMadeAgainOnAHolderTheViewNeverKeyedStays(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	before := b.inodeOf("t2", "Shows/D")
	b.birthOf("t2", "Shows/D")
	// The view's clock is the disks' own, as the daemon's is: the rename is journaled after t2's folder was made.
	b.now = time.Now().UnixNano() + 1_000_000_000
	w, handles := b.viewAndHandles()
	handles.Drop("t2")
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t2", "media/Shows/D") || b.exists("t2", "media/Shows/E") {
		t.Fatal("the rename is not made on t1 alone")
	}
	waitPast(b.now)
	// Made first under another name, so that the new folder cannot take the inode of the one removed.
	b.mkdir("t2", "Shows/new")
	if err := os.Remove(filepath.Join(b.dirs["t2"], "media", "Shows/D")); err != nil {
		t.Fatal(err)
	}
	b.rename("t2", "Shows/new", "Shows/D")
	again := b.inodeOf("t2", "Shows/D")
	if again == before || again == 0 {
		t.Fatalf("the folder made again has the inode %d, the one removed %d", again, before)
	}
	b.passes(6)
	if b.exists("t2", "media/Shows/E") {
		t.Error("t2's folder made again at Shows/D went to Shows/E")
	}
	if got := b.inodeOf("t2", "Shows/D"); got != again {
		t.Errorf("t2 holds at Shows/D the inode %d, not the folder the user made, %d", got, again)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") {
		t.Error("t1 no longer holds Shows/E/e1.mkv")
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Flaw 47's form with a folder's job, fixed with the same remedy, "born-after": Shows/D holds a file on t1 and t2; the
// view renames it to Shows/E with no handle on t2, which it never keys, made on t1 alone; then t2 is lost, and the
// passes decide t1's move, the view's, and queue t2's folder's job, Shows/D to Shows/E. Meanwhile a user takes t2's
// folder out of the pool directly, and makes another, empty, at Shows/D. That new folder, born after the rename was
// journaled, is a user's, and stays at Shows/D once t2 is back: the job does not take it, and t2's copy is made again
// at Shows/E. Before, with no key for t2, the job took to Shows/E the folder t2's walk recorded at Shows/D. Nothing was
// lost.
func TestAFolderMadeAgainOnAHolderTheViewNeverKeyedWhileItsJobWaitedStays(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.scan(true)
	b.birthOf("t2", "Shows/D")
	// The view's clock is the disks' own, as the daemon's is: the rename is journaled after t2's folder was made.
	b.now = time.Now().UnixNano() + 1_000_000_000
	journaled := b.now
	w, handles := b.viewAndHandles()
	handles.Drop("t2")
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t2", "media/Shows/D/e1.mkv") {
		t.Fatal("the rename is not made on t1 alone")
	}
	b.gone[b.dirs["t2"]] = true
	b.passes(2)
	waitPast(journaled)
	// Out of the pool, not removed: its inode stays taken, so the folder made after it gets another one.
	if err := os.Rename(filepath.Join(b.dirs["t2"], "media", "Shows/D"), filepath.Join(b.dirs["t2"], "away")); err != nil {
		t.Fatal(err)
	}
	b.mkdir("t2", "Shows/D")
	made := b.inodeOf("t2", "Shows/D")
	delete(b.gone, b.dirs["t2"])
	b.passes(6)
	// t2's copy, taken out with its folder, is made again at its file's path, in a folder Atoll makes there.
	if b.exists("t2", "media/Shows/E") && b.inodeOf("t2", "Shows/E") == made {
		t.Error("t2's folder made again at Shows/D went to Shows/E")
	}
	if got := b.inodeOf("t2", "Shows/D"); got != made {
		t.Errorf("t2 holds at Shows/D the inode %d, not the folder the user made, %d", got, made)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") {
		t.Error("t1 no longer holds Shows/E/e1.mkv")
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Which holder of the view's rename of Shows/D the journal never keyed holds a folder at the old name again (madeOn;
// flaw 47, the maintainer's remedy of 2026-12-06, "born-after"): t2, keyed by nothing, when its folder there was born
// after the rename was journaled, and not at that very time nor before; nor with no creation time to read, nor when the
// catalog records that folder as one Atoll made itself, nor when the rename keyed no holder at all, as one journaled
// before holders were keyed.
func TestWhichHolderTheViewNeverKeyedMadeTheFolderAgain(t *testing.T) {
	for _, tc := range []struct {
		name      string
		since     int64 // the journal's time, after the folder's birth
		keyed     bool  // t2 keyed, by another folder
		birthless bool
		own       bool
		none      bool // no holder keyed, not even t1
		want      bool
	}{
		{"born before the journal", 1, false, false, false, false, false},
		{"born at the journal's time", 0, false, false, false, false, false},
		{"born after the journal", -1, false, false, false, false, true},
		{"born after, no creation time to read", -1, false, true, false, false, false},
		{"born after, a folder Atoll made there", -1, false, false, true, false, false},
		{"keyed by another folder, born before the journal", 1, true, false, false, false, true},
		{"born after, no holder keyed", -1, false, false, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.realClock()
			b.write("t1", "Shows/D/e1.mkv", "the episode")
			// t1's folder, the one its key names, born before the journal's time whatever it is: born-after is read on
			// every holder.
			waitPast(b.birthOf("t1", "Shows/D"))
			b.write("t2", "Shows/D/e1.mkv", "the episode")
			b.scan(true)
			born := b.birthOf("t2", "Shows/D")
			if tc.own {
				b.exec("UPDATE entries SET created_by = 'atoll' WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)")
			}
			if tc.birthless {
				b.tops[b.dirs["t2"]] = func(top fsx.Dir) fsx.Dir { return &birthlessDir{Dir: top} }
			}
			p := unitPass(t, b, nil)
			v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
				State: catalog.OpDone, Holders: []string{"t1", "t2"}, AtNS: born + tc.since,
				HolderKeys: map[string]string{"t1": strconv.FormatUint(b.inode("t1", "Shows/D"), 10)}}
			if tc.keyed {
				v.HolderKeys["t2"] = "1"
			}
			if tc.none {
				v.HolderKeys = nil
			}
			made, err := p.madeOn(t.Context(), &v)
			if err != nil {
				t.Fatal(err)
			}
			if made["t1"] || made["t2"] != tc.want {
				t.Errorf("made again: %v, want t2 %v", made, tc.want)
			}
		})
	}
}
