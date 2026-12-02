package ops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// The swap of two names through <workdir>/tmp/, on a disk whose driver cannot exchange them (specs.md §15.12, A cycle,
// §17.2): its three steps, and the reprise of its two renames, a copy in tmp/ put at one of its names first.

const (
	swapA = "the file at a"
	swapB = "the file at b, longer"
)

// swapPool is a pool whose disk holds pa and pb, logical paths, scanned.
func swapPool(t *testing.T, pa, pb string) *pool {
	t.Helper()
	return newPool(t, func(mount string) {
		for name, text := range map[string]string{pa: swapA, pb: swapB} {
			full := filepath.Join(mount, "media", name)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// beginSwap journals the two renames of a swap of pa and pb, as jobs.exchange does: pa to pb, then pb to pa.
func (p *pool) beginSwap(pa, pb string) (a, b *Op, rowA, rowB *catalog.KnownCopy) {
	p.t.Helper()
	rowA, rowB = p.copyRow(pa), p.copyRow(pb)
	journaled, err := catalog.BeginHeldRenames(p.t.Context(), p.db, "t1", []catalog.Rename{
		{Path: pa, Target: pb, FileKey: rowA.FileKey.String}, {Path: pb, Target: pa, FileKey: rowB.FileKey.String},
	}, repriseNow, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	return journaled[0], journaled[1], rowA, rowB
}

// read gives what a name of the disk holds, "" for nothing.
func (p *pool) read(rel string) string {
	p.t.Helper()
	data, err := os.ReadFile(filepath.Join(p.mount, rel))
	if err != nil {
		return ""
	}
	return string(data)
}

// parked gives the names <workdir>/tmp/ holds.
func (p *pool) parked() []string {
	p.t.Helper()
	entries, err := os.ReadDir(filepath.Join(p.mount, "Atoll", "tmp"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// move renames a name of the disk, as a stop of a swap leaves it, or a user's move.
func (p *pool) move(from, to string) {
	p.t.Helper()
	if err := os.Rename(filepath.Join(p.mount, from), filepath.Join(p.mount, to)); err != nil {
		p.t.Fatal(err)
	}
}

// write writes a file of the disk.
func (p *pool) write(rel, text string) {
	p.t.Helper()
	if err := os.WriteFile(filepath.Join(p.mount, rel), []byte(text), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

// A swap through tmp/ that runs to its end leaves each copy at the other's name, the same inode, and tmp/ empty; killed
// before each of its writes in turn, as kill -9 leaves it, the reprise of its two renames leaves nothing planned, nothing
// in tmp/, each copy at a name, and both renames done when the copies swapped, both undone when they did not. So on a
// disk without RENAME_NOREPLACE, each step a link then an unlink.
func TestASwapThroughTmpKilledBeforeEachWrite(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver func(call, name string) error
	}{
		{"with RENAME_NOREPLACE", nil},
		{"without RENAME_NOREPLACE", func(call, _ string) error {
			if call == "rename" {
				return syscall.EINVAL
			}
			return nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := &killer{driver: tc.driver}
			p := swapPool(t, "a", "b")
			keyA, keyB := keyAt(t, p.mount, "media/a"), keyAt(t, p.mount, "media/b")
			a, b, rowA, rowB := p.beginSwap("a", "b")
			if _, _, _, _, err := p.disk(k.fail).SwapThroughTmp(a, b, rowA, rowB); err != nil {
				t.Fatalf("with nothing failing: %v", err)
			}
			if p.read("media/a") != swapB || p.read("media/b") != swapA || keyAt(t, p.mount, "media/b") != keyA || keyAt(t, p.mount, "media/a") != keyB {
				t.Fatalf("not swapped: a %q, b %q", p.read("media/a"), p.read("media/b"))
			}
			if left := p.parked(); len(left) != 0 {
				t.Fatalf("tmp/ holds %q", left)
			}
			total := k.writes
			for at := 1; at <= total+1; at++ {
				where := fmt.Sprintf("killed before write %d of %d", at, total)
				p := swapPool(t, "a", "b")
				a, b, rowA, rowB := p.beginSwap("a", "b")
				_, _, _, _, _ = p.disk((&killer{at: at, driver: tc.driver}).fail).SwapThroughTmp(a, b, rowA, rowB)
				if _, err := p.recover(); err != nil {
					t.Errorf("%s: the reprise: %v", where, err)
					continue
				}
				if n := p.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
					t.Errorf("%s: %d operations left planned", where, n)
				}
				if left := p.parked(); len(left) != 0 {
					t.Errorf("%s: tmp/ holds %q", where, left)
				}
				stateA, stateB := p.opState(a.ID), p.opState(b.ID)
				switch got := p.read("media/a") + "|" + p.read("media/b"); {
				case got == swapB+"|"+swapA && stateA == "done" && stateB == "done":
				case got == swapA+"|"+swapB && stateA == "undone" && stateB == "undone":
				default:
					t.Errorf("%s: a|b hold %q, the renames %s and %s", where, got, stateA, stateB)
				}
				if at > total && (stateA != "done" || stateB != "done") {
					t.Errorf("%s: it all ran, and the renames are %s and %s", where, stateA, stateB)
				}
			}
		})
	}
}

// Killed right after the first step's move, before its syncs, the swap leaves the copy's name in tmp/ not yet durable:
// the reprise syncs that file and tmp/ before any folder of the library, as the reprise of the first rename syncs the
// folder the copy left, which would make its old name gone for good while its new one is not, and a power cut then
// leaves it with neither on ntfs3 (specs.md §17.1, §17.2). Found by TLC in a first draft (Folders.tla, ExchangeTmp,
// NoUserDataLost; conformance/models/README.md): that draft synced the library's folder first.
func TestTheRepriseOfASwapMakesTmpDurableFirst(t *testing.T) {
	p := swapPool(t, "a", "b")
	a, b, rowA, rowB := p.beginSwap("a", "b")
	moved := false
	_, _, _, _, _ = p.disk(func(call, name string) error {
		if moved {
			return errKilled
		}
		if call == "rename" && name == fmt.Sprintf("%d.part", b.ID) {
			moved = true
		}
		return nil
	}).SwapThroughTmp(a, b, rowA, rowB)
	if !moved {
		t.Fatal("the first step never moved")
	}
	var synced []string
	planned, err := catalog.PlannedOps(t.Context(), p.db)
	if err != nil {
		t.Fatal(err)
	}
	d := p.disk(func(call, name string) error {
		if call == "sync" {
			synced = append(synced, name)
		}
		return nil
	})
	if _, err := d.Recover(t.Context(), p.db, planned, repriseNow, retention); err != nil {
		t.Fatal(err)
	}
	if len(synced) == 0 || synced[0] != "tmp" {
		t.Errorf("the folders synced, in order: %q; want tmp/ first", synced)
	}
	if p.read("media/a") != swapA || p.read("media/b") != swapB {
		t.Errorf("a|b hold %q|%q, want them as they were", p.read("media/a"), p.read("media/b"))
	}
}

// A first step whose look after fails, for another reason than a file not the copy, ends the swap for the table of
// §17.2, whose reprise of the first rename syncs the folder the copy left: tmp/ is synced first, so that the copy's
// name there is durable before its old one is gone for good.
func TestASwapStoppedAfterItsFirstMoveMakesTmpDurable(t *testing.T) {
	p := swapPool(t, "a", "b")
	a, b, rowA, rowB := p.beginSwap("a", "b")
	park := fmt.Sprintf("%d.part", b.ID)
	moved := false
	var synced []string
	_, _, _, _, err := p.disk(func(call, name string) error {
		switch {
		case call == "rename" && name == park:
			moved = true
		case moved && call == "stat" && name == park:
			return syscall.EACCES
		case moved && call == "sync":
			synced = append(synced, name)
		}
		return nil
	}).SwapThroughTmp(a, b, rowA, rowB)
	if err == nil || errors.Is(err, ErrDiskLost) || errors.Is(err, ErrPathTaken) || errors.Is(err, ErrGone) {
		t.Fatalf("the swap gave %v, want the table's", err)
	}
	if len(synced) == 0 || synced[0] != "tmp" {
		t.Errorf("the folders synced once the copy moved: %q; want tmp/ first", synced)
	}
}

// A file saved at a's name before the second step goes back there, and b's copy back from tmp/ to b's name, whose
// folder is synced before tmp/ is: the name the copy came back to is durable before the one it left is gone for good
// (specs.md §17.1). Both renames are then to be undone.
func TestASwapPutBackSyncsTheNameBeforeTmp(t *testing.T) {
	p := swapPool(t, "d/a", "b")
	a, b, rowA, rowB := p.beginSwap("d/a", "b")
	park := fmt.Sprintf("%d.part", b.ID)
	var synced []string
	back, unparked := false, false
	_, _, _, _, err := p.disk(func(call, name string) error {
		switch {
		case call == "rename" && name == "b" && !back:
			// The second step: a program saves a file at d/a right before it.
			p.write("media/d/a.new", "a file saved at d/a")
			p.move("media/d/a.new", "media/d/a")
		case call == "rename" && name == "a":
			// What the second step brought to b goes back to d/a.
			back = true
		case call == "rename" && name == "b" && back:
			// Then b's copy leaves tmp/ for b.
			unparked = true
		case unparked && call == "sync":
			synced = append(synced, name)
		}
		return nil
	}).SwapThroughTmp(a, b, rowA, rowB)
	if !errors.Is(err, ErrExchangedBack) {
		t.Fatalf("the swap gave %v, want the put back", err)
	}
	if p.read("media/b") != swapB || p.read("media/d/a") != "a file saved at d/a" || p.read(filepath.Join("Atoll", "tmp", park)) != "" {
		t.Errorf("b holds %q, d/a %q, tmp/ %q", p.read("media/b"), p.read("media/d/a"), p.read(filepath.Join("Atoll", "tmp", park)))
	}
	media, tmp := slices.Index(synced, "media"), slices.Index(synced, "tmp")
	if media < 0 || tmp < 0 || tmp < media {
		t.Errorf("the folders synced once things went back, in order: %q; want media/ before tmp/", synced)
	}
}

// The reprise of a rename finds what its swap left in tmp/ (specs.md §17.2): the copy goes to its target when that is
// free, or back to the name it left; another file goes back to the name the copy left, waits while that holds
// another, and is left as it is when the copy is still there, as nothing of the swap's is then in tmp/; with both names
// taken, the copy waits, ErrWaitsInTmp, its rename planned; the folder of its target gone, the name it left is tried.
func TestTheRepriseOfASwapFindsTmp(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pa, pb string
		// arrange leaves the disk as a stop of the swap and a user left it, the swap's first rename pa to pb and its
		// second pb to pa, whose copy goes to tmp/<id>.part, park.
		arrange func(p *pool, park string)
		// a and b are what pa and pb hold once the reprise is over, and parked what tmp/ holds.
		a, b, parked   string
		stateA, stateB string
		err            error
	}{
		{
			name: "parked, its target taken, the name it left free: back", pa: "a", pb: "b",
			arrange: func(p *pool, park string) { p.move("media/b", park) },
			a:       swapA, b: swapB, stateA: "undone", stateB: "undone",
		},
		{
			name: "parked, its target free: on", pa: "a", pb: "b",
			arrange: func(p *pool, park string) {
				p.move("media/b", park)
				p.move("media/a", "media/b")
			},
			a: swapB, b: swapA, stateA: "done", stateB: "done",
		},
		{
			name: "parked, both names taken: it waits", pa: "a", pb: "b",
			arrange: func(p *pool, park string) {
				p.move("media/b", park)
				p.write("media/b", "a user's new file")
			},
			a: swapA, b: "a user's new file", parked: swapB, stateA: "undone", stateB: "planned", err: ErrWaitsInTmp,
		},
		{
			name: "parked, the first copy and its folder removed: back", pa: "d/a", pb: "b",
			arrange: func(p *pool, park string) {
				p.move("media/b", park)
				if err := os.RemoveAll(filepath.Join(p.mount, "media", "d")); err != nil {
					p.t.Fatal(err)
				}
			},
			a: "", b: swapB, stateA: "undone", stateB: "undone",
		},
		{
			name: "another file there, the name the copy left free: back there", pa: "a", pb: "b",
			arrange: func(p *pool, park string) {
				p.write("media/b.new", "a file saved at b")
				p.move("media/b.new", "media/b")
				p.move("media/b", park)
			},
			a: swapA, b: "a file saved at b", stateA: "undone", stateB: "undone",
		},
		{
			name: "another file there, the name the copy left taken: it waits", pa: "a", pb: "b",
			arrange: func(p *pool, park string) {
				p.write("media/b.new", "a file saved at b")
				p.move("media/b.new", "media/b")
				p.move("media/b", park)
				p.write("media/b", "another, made at b")
			},
			a: swapA, b: "another, made at b", parked: "a file saved at b", stateA: "undone", stateB: "planned", err: ErrWaitsInTmp,
		},
		{
			name: "another file there, both names free: back to the name the copy left", pa: "a", pb: "b",
			arrange: func(p *pool, park string) {
				p.write("media/b.new", "a file saved at b")
				p.move("media/b.new", "media/b")
				p.move("media/b", park)
				if err := os.Remove(filepath.Join(p.mount, "media", "a")); err != nil {
					p.t.Fatal(err)
				}
			},
			a: "", b: "a file saved at b", stateA: "undone", stateB: "undone",
		},
		{
			name: "another file there, the copy still at the name it left: left as it is", pa: "a", pb: "b",
			arrange: func(p *pool, park string) { p.write(park, "what an older catalog left") },
			a:       swapA, b: swapB, parked: "what an older catalog left", stateA: "undone", stateB: "undone",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := swapPool(t, tc.pa, tc.pb)
			a, b, _, _ := p.beginSwap(tc.pa, tc.pb)
			park := filepath.Join("Atoll", "tmp", fmt.Sprintf("%d.part", b.ID))
			if err := os.MkdirAll(filepath.Join(p.mount, "Atoll", "tmp"), 0o700); err != nil {
				t.Fatal(err)
			}
			tc.arrange(p, park)
			if _, err := p.recover(); !errors.Is(err, tc.err) {
				t.Errorf("the reprise: %v, want %v", err, tc.err)
			}
			if got := p.read("media/" + tc.pa); got != tc.a {
				t.Errorf("%s holds %q, want %q", tc.pa, got, tc.a)
			}
			if got := p.read("media/" + tc.pb); got != tc.b {
				t.Errorf("%s holds %q, want %q", tc.pb, got, tc.b)
			}
			if got := p.read(park); got != tc.parked {
				t.Errorf("tmp/ holds %q, want %q", got, tc.parked)
			}
			if got := p.opState(a.ID); got != tc.stateA {
				t.Errorf("the first rename is %s, want %s", got, tc.stateA)
			}
			if got := p.opState(b.ID); got != tc.stateB {
				t.Errorf("the second rename is %s, want %s", got, tc.stateB)
			}
		})
	}
}
