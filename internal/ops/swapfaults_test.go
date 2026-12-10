package ops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/names"
)

// The swap of two names through <workdir>/tmp/ when its disk fails it, at each call, or a user changes a name between
// its steps, and the reprise of what it left when its disk fails that (specs.md §15.12, A cycle, §17.1, §17.2).

// ntfsDisk opens the pool's disk as the NTFS disk a swap through tmp/ is for, its calls through fail.
func (p *pool) ntfsDisk(fail func(call, name string) error) *Disk {
	p.t.Helper()
	p.config.Disks[0].FS = names.NTFS
	return p.disk(fail)
}

// swapAt says where a swap of d/a and b left each copy: "a", "b", "tmp", or "" when it is at none of those names.
func (p *pool) swapAt(park string) (copyA, copyB string) {
	p.t.Helper()
	for _, place := range []struct{ name, rel string }{{"a", "media/d/a"}, {"b", "media/b"}, {"tmp", filepath.Join("Atoll", "tmp", park)}} {
		switch p.read(place.rel) {
		case swapA:
			copyA = place.name
		case swapB:
			copyB = place.name
		}
	}
	return copyA, copyB
}

// resolvedSwap checks that a reprise resolved a swap of d/a and b whole: no error, nothing planned, nothing in tmp/,
// and each copy at the other's name with both renames done, or at its own with both undone.
func (p *pool) resolvedSwap(where string, a, b *Op) {
	p.t.Helper()
	if _, err := p.recover(); err != nil {
		p.t.Errorf("%s: the reprise: %v", where, err)
		return
	}
	if n := p.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
		p.t.Errorf("%s: %d operations left planned", where, n)
	}
	if left := p.parked(); len(left) != 0 {
		p.t.Errorf("%s: tmp/ holds %q", where, left)
	}
	stateA, stateB := p.opState(a.ID), p.opState(b.ID)
	switch got := p.read("media/d/a") + "|" + p.read("media/b"); {
	case got == swapB+"|"+swapA && stateA == "done" && stateB == "done":
	case got == swapA+"|"+swapB && stateA == "undone" && stateB == "undone":
	default:
		p.t.Errorf("%s: d/a|b hold %q, the renames %s and %s", where, got, stateA, stateB)
	}
}

// wayAgain says whether a call of a sweep opens a folder right after another was opened: a folder is reached through
// each one above it, and the first of the way failing is what its caller answers, as for any of them.
func wayAgain(calls []string, i int) bool {
	return i > 0 && strings.HasPrefix(calls[i], "opendir ") && strings.HasPrefix(calls[i-1], "opendir ")
}

// oneFault is what a sweep of a swap's steps fails a call with: EIO for a sync, whose failure is the disk lost whatever
// it says (specs.md §17.1), and EACCES for any other, a refusal that says nothing of the disk nor of the names, which
// the steps answer otherwise than a disk lost. EIO from any other call is the disk lost as each move classifies it,
// swept with every move (sweep_test.go).
func oneFault(call string) error {
	if syncs[strings.Fields(call)[0]] {
		return syscall.EIO
	}
	return syscall.EACCES
}

// Each step of a swap through tmp/ is durable before the next begins: the file at its new name, then that folder, then
// the one it left; both folders get their times back at the end, then are synced (specs.md §15.12, A cycle, §17.1). And
// the swap says what each copy is at its new name, and was right before.
func TestASwapThroughTmpMakesEachStepDurableBeforeTheNext(t *testing.T) {
	p := swapPool(t, "d/a", "b")
	keyA, keyB := keyAt(t, p.mount, "media/d/a"), keyAt(t, p.mount, "media/b")
	a, b, rowA, rowB := p.beginSwap("d/a", "b")
	park := fmt.Sprintf("%d.part", b.ID)
	var calls []string
	movedA, movedB, seenA, seenB, err := p.ntfsDisk(func(call, name string) error {
		switch call {
		case "rename", "syncentry", "sync", "setmtime":
			calls = append(calls, call+" "+name)
		}
		return nil
	}).SwapThroughTmp(a, b, rowA, rowB)
	if err != nil {
		t.Fatal(err)
	}
	if movedA == nil || movedB == nil || seenA == nil || seenB == nil || keyOf(&movedA.Stat) != keyA || keyOf(&movedB.Stat) != keyB || keyOf(seenA) != keyA ||
		keyOf(seenB) != keyB || keyAt(t, p.mount, "media/b") != keyA || keyAt(t, p.mount, "media/d/a") != keyB {
		t.Errorf("the swap says it moved %+v and %+v, seen %+v and %+v", movedA, movedB, seenA, seenB)
	}
	want := []string{
		"rename " + park, "syncentry " + park, "sync tmp", "sync media",
		"rename b", "syncentry b", "sync media", "sync d",
		"rename a", "syncentry a", "sync d", "sync tmp", "setmtime d", "setmtime media", "sync d", "sync media",
	}
	if first := slices.Index(calls, "rename "+park); first < 0 || !slices.Equal(calls[first:], want) {
		t.Errorf("the steps made\n%q\nwant\n%q", calls, want)
	}
}

// A swap through tmp/ that its disk fails at any call of its steps, once the first moved a copy, loses neither copy:
// each is at one of its names or in tmp/. A sync that fails is the disk lost, and a refusal never is, nor is it taken
// for a name gone, taken or refused, which would say that nothing moved, nor for a put back. No error means the swap is
// done, and the reprise of both renames resolves them together, whatever the swap left: both done, or both undone. On
// the NTFS disk the swap is for; what fails before the first move moves nothing, as for any move (sweep_test.go), and its
// moves without RENAME_NOREPLACE, as ntfs-3g refuses it, are those every move makes, killed at each of their writes in a
// swap (swap_test.go).
func TestASwapThroughTmpLosesNothingWhereverItFails(t *testing.T) {
	run := func(f *faults) (*pool, *Op, *Op, error) {
		p := swapPool(t, "d/a", "b")
		a, b, rowA, rowB := p.beginSwap("d/a", "b")
		d := p.ntfsDisk(f.fail)
		f.arm(true)
		_, _, _, _, err := d.SwapThroughTmp(a, b, rowA, rowB)
		f.arm(false)
		return p, a, b, err
	}
	ref := &faults{}
	p, _, b, err := run(ref)
	if err != nil {
		t.Fatalf("with nothing failing: %v", err)
	}
	if copyA, copyB := p.swapAt(fmt.Sprintf("%d.part", b.ID)); copyA != "b" || copyB != "a" {
		t.Fatalf("with nothing failing, the copies of a and b are at %q and %q", copyA, copyB)
	}
	first := slices.Index(ref.calls, fmt.Sprintf("rename %d.part", b.ID))
	if first < 0 {
		t.Fatalf("no first step: %q", ref.calls)
	}
	for i := first; i < len(ref.calls); i++ {
		call := ref.calls[i]
		inject := oneFault(call)
		sync := syncs[strings.Fields(call)[0]]
		where := fmt.Sprintf("call %d of %d (%s) failing with %v", i+1, len(ref.calls), call, inject)
		p, a, b, err := run(&faults{at: i + 1, err: inject})
		copyA, copyB := p.swapAt(fmt.Sprintf("%d.part", b.ID))
		if copyA == "" || copyB == "" {
			t.Errorf("%s: a copy is lost, a's at %q and b's at %q (%v)", where, copyA, copyB, err)
			continue
		}
		switch {
		case err == nil && (copyA != "b" || copyB != "a"):
			t.Errorf("%s: no error, and the copies of a and b are at %q and %q", where, copyA, copyB)
		case err == nil && sync:
			t.Errorf("%s: no error", where)
		case errors.Is(err, ErrGone), errors.Is(err, ErrPathTaken), errors.Is(err, ErrNameRefused), errors.Is(err, ErrExchangedBack):
			t.Errorf("%s: taken for a change of a name: %v", where, err)
		case sync && (!errors.Is(err, ErrDiskLost) || !errors.Is(err, syscall.EIO)):
			t.Errorf("%s: not the disk lost: %v", where, err)
		case !sync && errors.Is(err, ErrDiskLost):
			t.Errorf("%s: a refusal taken for the disk lost: %v", where, err)
		}
		p.resolvedSwap(where, a, b)
	}
}

// A swap stopped once its first step moved b's copy to tmp/, by a look there that fails, makes that name durable before
// the table of §17.2 resolves it: the file in tmp/ synced, then tmp/; a disk that fails either is lost, and the table
// waits for the reprise. A file there that cannot be opened to sync it, for a reason that is not the disk's, still has
// tmp/ synced, and the swap goes to the table (specs.md §17.1, §17.2).
func TestASwapStoppedAfterItsFirstMoveSaysWhatItsSyncsSay(t *testing.T) {
	for _, tc := range []struct {
		name string
		// fail is what the sync of a call, its kind and name given, answers once the first step moved; nil for none.
		fail func(call, park string) error
		lost bool
	}{
		{"the file's sync failing", func(call, _ string) error {
			if call == "syncentry" {
				return syscall.EIO
			}
			return nil
		}, true},
		{"tmp/'s sync failing", func(call, _ string) error {
			if call == "sync" {
				return syscall.EIO
			}
			return nil
		}, true},
		{"the file not opened to sync it", func(call, park string) error {
			if call == "syncentry" {
				return fmt.Errorf("open %q: %w: %w", park, fsx.ErrNotOpened, syscall.EMFILE)
			}
			return nil
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := swapPool(t, "d/a", "b")
			a, b, rowA, rowB := p.beginSwap("d/a", "b")
			park := fmt.Sprintf("%d.part", b.ID)
			moved := false
			var synced []string
			_, _, _, _, err := p.ntfsDisk(func(call, name string) error {
				switch {
				case call == "rename" && name == park:
					moved = true
				case !moved:
				case call == "stat" && name == park:
					return syscall.EACCES
				case call == "syncentry" && name == park, call == "sync" && name == "tmp":
					synced = append(synced, call+" "+name)
					return tc.fail(call, park)
				}
				return nil
			}).SwapThroughTmp(a, b, rowA, rowB)
			if errors.Is(err, ErrDiskLost) != tc.lost || !tc.lost && !errors.Is(err, errHalfMade) {
				t.Errorf("the swap gave %v", err)
			}
			if want := []string{"syncentry " + park, "sync tmp"}; !tc.lost && !slices.Equal(synced, want) {
				t.Errorf("synced %q, want %q", synced, want)
			}
			if p.read(filepath.Join("Atoll", "tmp", park)) != swapB || p.read("media/d/a") != swapA {
				t.Errorf("tmp/ holds %q, d/a %q", p.parked(), p.read("media/d/a"))
			}
			p.resolvedSwap(tc.name, a, b)
		})
	}
}

// A move of the second step that fails, for another reason than the copy gone, leaves b's copy in tmp/ for the table
// of §17.2, never put back as for a user's change.
func TestASwapWhoseSecondMoveFailsGoesToTheTable(t *testing.T) {
	p := swapPool(t, "d/a", "b")
	a, b, rowA, rowB := p.beginSwap("d/a", "b")
	park := fmt.Sprintf("%d.part", b.ID)
	refused := false
	_, _, _, _, err := p.ntfsDisk(func(call, name string) error {
		if call == "rename" && name == "b" && !refused {
			refused = true
			return syscall.EACCES
		}
		return nil
	}).SwapThroughTmp(a, b, rowA, rowB)
	if !errors.Is(err, errHalfMade) || errors.Is(err, ErrExchangedBack) || p.read(filepath.Join("Atoll", "tmp", park)) != swapB || p.read("media/d/a") != swapA {
		t.Errorf("%v; tmp/ holds %q, d/a %q", err, p.parked(), p.read("media/d/a"))
	}
	p.resolvedSwap("the second move refused", a, b)
}

// A user's change between the steps of a swap through tmp/ puts back what the swap moved, when the names allow it, or
// leaves the copy in tmp/ for the reprise: a file saved at b right before the first step goes back to b; a's copy
// deleted before the second step has b's copy put back at b, a left free; a's name taken by a new file before the third
// step leaves b's copy in tmp/, waiting, until a is free again. Nothing a user wrote is lost, and every copy is at a
// name or in tmp/ (specs.md §15.12, A cycle, §17.2).
func TestASwapThroughTmpKeepsWhatAUserChanged(t *testing.T) {
	t.Run("a file saved at b before the first step", func(t *testing.T) {
		p := swapPool(t, "d/a", "b")
		a, b, rowA, rowB := p.beginSwap("d/a", "b")
		park := fmt.Sprintf("%d.part", b.ID)
		saved := false
		_, _, _, _, err := p.ntfsDisk(func(call, name string) error {
			if call == "rename" && name == park && !saved {
				saved = true
				p.write("media/b.new", "a file saved at b")
				p.move("media/b.new", "media/b")
			}
			return nil
		}).SwapThroughTmp(a, b, rowA, rowB)
		if !errors.Is(err, ErrExchangedBack) {
			t.Fatalf("the swap gave %v, want the put back", err)
		}
		if p.read("media/b") != "a file saved at b" || p.read("media/d/a") != swapA || len(p.parked()) != 0 {
			t.Errorf("b holds %q, d/a %q, tmp/ %q", p.read("media/b"), p.read("media/d/a"), p.parked())
		}
	})
	t.Run("a's copy deleted before the second step", func(t *testing.T) {
		p := swapPool(t, "d/a", "b")
		a, b, rowA, rowB := p.beginSwap("d/a", "b")
		park := fmt.Sprintf("%d.part", b.ID)
		parked, deleted := false, false
		_, _, _, _, err := p.ntfsDisk(func(call, name string) error {
			switch {
			case call == "rename" && name == park:
				parked = true
			case parked && !deleted && call == "stat" && name == "a":
				deleted = true
				if err := os.Remove(filepath.Join(p.mount, "media", "d", "a")); err != nil {
					p.t.Fatal(err)
				}
			}
			return nil
		}).SwapThroughTmp(a, b, rowA, rowB)
		if !errors.Is(err, ErrExchangedBack) {
			t.Fatalf("the swap gave %v, want the put back", err)
		}
		if p.read("media/b") != swapB || p.read("media/d/a") != "" || len(p.parked()) != 0 {
			t.Errorf("b holds %q, d/a %q, tmp/ %q", p.read("media/b"), p.read("media/d/a"), p.parked())
		}
	})
	t.Run("a's copy deleted and b taken before the second step", func(t *testing.T) {
		p := swapPool(t, "d/a", "b")
		a, b, rowA, rowB := p.beginSwap("d/a", "b")
		park := fmt.Sprintf("%d.part", b.ID)
		parked, changed := false, false
		_, _, _, _, err := p.ntfsDisk(func(call, name string) error {
			switch {
			case call == "rename" && name == park:
				parked = true
			case parked && !changed && call == "stat" && name == "a":
				changed = true
				if err := os.Remove(filepath.Join(p.mount, "media", "d", "a")); err != nil {
					p.t.Fatal(err)
				}
				p.write("media/b", "a user's new file at b")
			}
			return nil
		}).SwapThroughTmp(a, b, rowA, rowB)
		if err == nil || errors.Is(err, ErrExchangedBack) || errors.Is(err, ErrDiskLost) || errors.Is(err, ErrGone) {
			t.Fatalf("the swap gave %v, want the table's", err)
		}
		if p.read("media/b") != "a user's new file at b" || p.read(filepath.Join("Atoll", "tmp", park)) != swapB {
			t.Fatalf("b holds %q, tmp/ %q", p.read("media/b"), p.parked())
		}
		// The reprise puts b's copy at a, free: its rename done; a's, its copy gone, undone.
		if _, err := p.recover(); err != nil {
			t.Fatal(err)
		}
		if p.read("media/d/a") != swapB || p.read("media/b") != "a user's new file at b" || len(p.parked()) != 0 || p.opState(a.ID) != "undone" ||
			p.opState(b.ID) != "done" {
			t.Errorf("d/a holds %q, b %q, tmp/ %q, the renames %s and %s", p.read("media/d/a"), p.read("media/b"), p.parked(), p.opState(a.ID),
				p.opState(b.ID))
		}
	})
	t.Run("a taken before the third step", func(t *testing.T) {
		p := swapPool(t, "d/a", "b")
		a, b, rowA, rowB := p.beginSwap("d/a", "b")
		park := fmt.Sprintf("%d.part", b.ID)
		moved, taken := false, false
		_, _, _, _, err := p.ntfsDisk(func(call, name string) error {
			switch {
			case call == "rename" && name == "b":
				moved = true
			case moved && !taken && call == "rename" && name == "a":
				taken = true
				p.write("media/d/a", "a user's new file at a")
			}
			return nil
		}).SwapThroughTmp(a, b, rowA, rowB)
		if err == nil || errors.Is(err, ErrExchangedBack) || errors.Is(err, ErrDiskLost) || errors.Is(err, ErrPathTaken) {
			t.Fatalf("the swap gave %v, want the table's", err)
		}
		if p.read("media/b") != swapA || p.read("media/d/a") != "a user's new file at a" || p.read(filepath.Join("Atoll", "tmp", park)) != swapB {
			t.Fatalf("b holds %q, d/a %q, tmp/ %q", p.read("media/b"), p.read("media/d/a"), p.parked())
		}
		// Both names taken, b's copy waits in tmp/, its rename planned; a's done.
		if _, err := p.recover(); !errors.Is(err, ErrWaitsInTmp) || p.opState(a.ID) != "done" || p.opState(b.ID) != "planned" {
			t.Fatalf("%v, the renames %s and %s", err, p.opState(a.ID), p.opState(b.ID))
		}
		// a free again, it goes there.
		if err := os.Rename(filepath.Join(p.mount, "media", "d", "a"), filepath.Join(p.mount, "media", "d", "a, kept")); err != nil {
			t.Fatal(err)
		}
		if _, err := p.recover(); err != nil || p.opState(b.ID) != "done" || p.read("media/d/a") != swapB || len(p.parked()) != 0 {
			t.Errorf("%v, the rename %s, d/a holds %q, tmp/ %q", err, p.opState(b.ID), p.read("media/d/a"), p.parked())
		}
	})
}

// The reprise of a swap stopped with b's copy in tmp/ and a's at b, which its disk fails at any call that makes tmp/
// durable or puts b's copy at a name, a sync with EIO, any other call with EACCES, loses neither copy, leaves what it
// cannot finish planned, and the next reprise finishes both renames: b's copy at a, a's at b, nothing in tmp/
// (specs.md §15.12, A cycle, §17.2). A failure is said, never an operation resolved on its strength. The way to a's
// name, which the reprise of every rename syncs first, is swept for a move to the trash (reprise_test.go).
func TestTheRepriseOfASwapLosesNothingWhereverItFails(t *testing.T) {
	start := func() (*pool, *Op, *Op) {
		p := swapPool(t, "d/a", "b")
		a, b, _, _ := p.beginSwap("d/a", "b")
		if err := os.MkdirAll(filepath.Join(p.mount, "Atoll", "tmp"), 0o700); err != nil {
			t.Fatal(err)
		}
		p.move("media/b", filepath.Join("Atoll", "tmp", fmt.Sprintf("%d.part", b.ID)))
		p.move("media/d/a", "media/b")
		return p, a, b
	}
	// reprise runs the reprise of b's rename alone.
	reprise := func(p *pool, f *faults, b *Op) error {
		d := p.ntfsDisk(f.fail)
		f.arm(true)
		defer f.arm(false)
		_, err := d.Recover(t.Context(), p.db, []Op{*b}, repriseNow, retention)
		return err
	}
	p, a, b := start()
	ref := &faults{}
	if err := reprise(p, ref, b); err != nil || p.opState(b.ID) != "done" || p.read("media/d/a") != swapB {
		t.Fatalf("with nothing failing: %v, the rename %s", err, p.opState(b.ID))
	}
	p.resolvedSwap("with nothing failing", a, b)
	// The calls that make tmp/ durable first, then, past the way to a's name, those that look at the names and put b's
	// copy at a, up to the sync of tmp/ it left.
	calls := ref.calls
	durable := slices.Index(calls, "sync tmp")
	unpark := durable + 1 + slices.Index(calls[durable+1:], "opendir Atoll")
	moved := slices.Index(calls, "rename a")
	end := moved + slices.Index(calls[moved:], "sync tmp")
	if durable < 0 || unpark <= durable || moved < 0 || end < moved {
		t.Fatalf("not the reprise expected: %q", calls)
	}
	for i, call := range calls {
		if i > durable && i < unpark || i > end || wayAgain(calls, i) {
			continue
		}
		inject := oneFault(call)
		where := fmt.Sprintf("call %d of %d (%s) failing with %v", i+1, len(calls), call, inject)
		p, a, b := start()
		err := reprise(p, &faults{at: i + 1, err: inject}, b)
		if copyA, copyB := p.swapAt(fmt.Sprintf("%d.part", b.ID)); copyA == "" || copyB == "" {
			t.Errorf("%s: a copy is lost, a's at %q and b's at %q (%v)", where, copyA, copyB, err)
			continue
		}
		sync := syncs[strings.Fields(call)[0]]
		switch state := p.opState(b.ID); {
		case err == nil && state != "done":
			t.Errorf("%s: no error, and the rename is %s", where, state)
		case err != nil && state != "planned":
			t.Errorf("%s: %v, and the rename is %s", where, err, state)
		case err != nil && !errors.Is(err, inject) && !errors.Is(err, ErrWaitsInTmp):
			t.Errorf("%s: the cause is lost: %v", where, err)
		case err == nil && sync:
			t.Errorf("%s: no error", where)
		case err != nil && !sync && i <= durable:
			// A refusal while tmp/ is made durable first leaves that name to the rename's own reprise, which goes on.
			t.Errorf("%s: %v, the reprise stopped", where, err)
		}
		p.resolvedSwap(where, a, b)
		if p.opState(a.ID) != "done" || p.opState(b.ID) != "done" {
			t.Errorf("%s: the next reprise leaves the renames %s and %s", where, p.opState(a.ID), p.opState(b.ID))
		}
	}
}

// On a disk without RENAME_NOREPLACE, as ntfs-3g refuses it, the reprise puts the copy a swap left in tmp/ at its
// target by a link, then the unlink of its name in tmp/, the file known by its inode, and both renames finish (specs.md
// §15.12, A cycle, §17.1).
func TestTheRepriseOfASwapPlacesWhatTmpHoldsByALink(t *testing.T) {
	p := swapPool(t, "d/a", "b")
	a, b, _, _ := p.beginSwap("d/a", "b")
	if err := os.MkdirAll(filepath.Join(p.mount, "Atoll", "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	p.move("media/b", filepath.Join("Atoll", "tmp", fmt.Sprintf("%d.part", b.ID)))
	p.move("media/d/a", "media/b")
	planned, err := catalog.PlannedOps(t.Context(), p.db)
	if err != nil {
		t.Fatal(err)
	}
	linked := false
	if _, err := p.ntfsDisk(func(call, name string) error {
		linked = linked || call == "link" && name == "a"
		return asNTFS3G(call, name)
	}).Recover(t.Context(), p.db, planned, repriseNow, retention); err != nil || !linked {
		t.Fatalf("%v, linked %v", err, linked)
	}
	if p.read("media/d/a") != swapB || p.read("media/b") != swapA || len(p.parked()) != 0 || p.opState(a.ID) != "done" || p.opState(b.ID) != "done" {
		t.Errorf("d/a holds %q, b %q, tmp/ %q, the renames %s and %s", p.read("media/d/a"), p.read("media/b"), p.parked(), p.opState(a.ID), p.opState(b.ID))
	}
}

// Before it resolves anything, the reprise makes durable each file a swap left in tmp/ under a rename it is given, then
// tmp/: a look there that fails for one rename is said, and leaves that rename to its own reprise, and the others' are
// made durable all the same, tmp/ first of every folder (specs.md §17.1, §17.2).
func TestTheRepriseOfASwapMakesTmpDurableWhateverItCannotLookAt(t *testing.T) {
	p := swapPool(t, "d/a", "b")
	a, b, _, _ := p.beginSwap("d/a", "b")
	if err := os.MkdirAll(filepath.Join(p.mount, "Atoll", "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	p.move("media/b", filepath.Join("Atoll", "tmp", fmt.Sprintf("%d.part", b.ID)))
	planned, err := catalog.PlannedOps(t.Context(), p.db)
	if err != nil {
		t.Fatal(err)
	}
	var synced []string
	_, err = p.ntfsDisk(func(call, name string) error {
		switch {
		case call == "stat" && name == fmt.Sprintf("%d.part", a.ID):
			return syscall.EACCES
		case call == "sync":
			synced = append(synced, name)
		}
		return nil
	}).Recover(t.Context(), p.db, planned, repriseNow, retention)
	if !errors.Is(err, syscall.EACCES) || p.opState(a.ID) != "planned" {
		t.Errorf("%v, the first rename %s", err, p.opState(a.ID))
	}
	if len(synced) == 0 || synced[0] != "tmp" {
		t.Errorf("the folders synced, in order: %q; want tmp/ first", synced)
	}
	p.resolvedSwap("a look that fails at the first rename's name in tmp/", a, b)
}

// A swap stopped between the link of a step and its unlink, on a disk without RENAME_NOREPLACE, leaves b's copy with two
// names, one in tmp/: the reprise drops that one, then syncs the copy at the name it keeps, the one it left at the first
// step or the one it took at the third, then tmp/, before it resolves the rename (specs.md §15.12, A cycle, §17.2).
func TestTheRepriseOfASwapStoppedBetweenALinkAndItsUnlink(t *testing.T) {
	for _, tc := range []struct {
		name string
		// arrange leaves the disk as the stop did, park the name in tmp/ of b's copy.
		arrange func(p *pool, park string)
		// kept is the name b's copy keeps, and state how both renames end.
		kept, state string
	}{
		{"the first step's", func(p *pool, park string) {
			link(p.t, p.mount, "media/b", park)
		}, "b", "undone"},
		{"the third step's", func(p *pool, park string) {
			if err := os.MkdirAll(filepath.Join(p.mount, "Atoll", "tmp"), 0o700); err != nil {
				p.t.Fatal(err)
			}
			p.move("media/b", park)
			p.move("media/d/a", "media/b")
			link(p.t, p.mount, park, "media/d/a")
		}, "a", "done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := swapPool(t, "d/a", "b")
			a, b, _, _ := p.beginSwap("d/a", "b")
			park := fmt.Sprintf("%d.part", b.ID)
			tc.arrange(p, filepath.Join("Atoll", "tmp", park))
			planned, err := catalog.PlannedOps(t.Context(), p.db)
			if err != nil {
				t.Fatal(err)
			}
			var calls []string
			if _, err := p.ntfsDisk(func(call, name string) error {
				switch call {
				case "unlink", "syncentry", "sync":
					calls = append(calls, call+" "+name)
				}
				return nil
			}).Recover(t.Context(), p.db, planned, repriseNow, retention); err != nil {
				t.Fatal(err)
			}
			dropped := slices.Index(calls, "unlink "+park)
			if want := []string{"unlink " + park, "syncentry " + tc.kept, "sync tmp"}; dropped < 0 || len(calls) < dropped+3 || !slices.Equal(calls[dropped:dropped+3], want) {
				t.Errorf("the reprise made %q; want %q", calls, want)
			}
			if p.opState(a.ID) != tc.state || p.opState(b.ID) != tc.state {
				t.Errorf("the renames are %s and %s", p.opState(a.ID), p.opState(b.ID))
			}
			p.resolvedSwap(tc.name, a, b)
		})
	}
}

// What a swap through tmp/ puts back, b's copy from tmp/ to its own name once a's copy went from its name before the
// second step, is durable before it says so: a disk that fails any step of that, the copy at its name, its folder, a's
// name, its folder, tmp/, both folders' times, is never said put back, and the table of §17.2 resolves both renames,
// nothing lost (specs.md §15.12, A cycle, §17.1).
func TestASwapPutBackThatFailsGoesToTheTable(t *testing.T) {
	run := func(at int) (*pool, *Op, *Op, []string, error) {
		p := swapPool(t, "d/a", "b")
		a, b, rowA, rowB := p.beginSwap("d/a", "b")
		park := fmt.Sprintf("%d.part", b.ID)
		parked, deleted, back := false, false, false
		var settle []string
		_, _, _, _, err := p.ntfsDisk(func(call, name string) error {
			switch {
			case call == "rename" && name == park:
				parked = true
			case parked && !deleted && call == "stat" && name == "a":
				deleted = true
				if err := os.Remove(filepath.Join(p.mount, "media", "d", "a")); err != nil {
					p.t.Fatal(err)
				}
			case deleted && !back && call == "rename" && name == "b":
				back = true
			case back:
				if settle = append(settle, call+" "+name); len(settle) == at {
					return syscall.EIO
				}
			}
			return nil
		}).SwapThroughTmp(a, b, rowA, rowB)
		return p, a, b, settle, err
	}
	p, a, b, settle, err := run(0)
	if !errors.Is(err, ErrExchangedBack) || p.read("media/b") != swapB {
		t.Fatalf("nothing failing: %v, b holds %q", err, p.read("media/b"))
	}
	p.resolvedPutBack("nothing failing", a, b)
	for i, call := range settle {
		// A look at a's name that fails says nothing: the sync of what is there tells. Nor does a close (closes).
		if strings.HasPrefix(call, "stat ") || closing(call) {
			continue
		}
		where := fmt.Sprintf("call %d of %d (%s) of the put back failing", i+1, len(settle), call)
		p, a, b, _, err := run(i + 1)
		if errors.Is(err, ErrExchangedBack) || err == nil {
			t.Errorf("%s: %v, said put back", where, err)
		}
		p.resolvedPutBack(where, a, b)
	}
}

// resolvedPutBack checks that a reprise resolved a swap of d/a and b put back once a's copy went: both renames undone,
// b's copy at b, nothing at a nor in tmp/.
func (p *pool) resolvedPutBack(where string, a, b *Op) {
	p.t.Helper()
	if _, err := p.recover(); err != nil {
		p.t.Errorf("%s: the reprise: %v", where, err)
		return
	}
	if p.read("media/b") != swapB || p.read("media/d/a") != "" || len(p.parked()) != 0 || p.opState(a.ID) != "undone" || p.opState(b.ID) != "undone" {
		p.t.Errorf("%s: b holds %q, d/a %q, tmp/ %q, the renames %s and %s", where, p.read("media/b"), p.read("media/d/a"), p.parked(), p.opState(a.ID),
			p.opState(b.ID))
	}
}

// The reprise makes durable first what a swap left in tmp/ under the renames it is given, past an operation of another
// disk and past a rename whose name in tmp/ holds nothing, whatever their order (specs.md §17.1, §17.2).
func TestTheRepriseOfASwapMakesTmpDurableFirstWhateverComesBefore(t *testing.T) {
	p := swapPool(t, "d/a", "b")
	a, b, _, _ := p.beginSwap("d/a", "b")
	if err := os.MkdirAll(filepath.Join(p.mount, "Atoll", "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	p.move("media/b", filepath.Join("Atoll", "tmp", fmt.Sprintf("%d.part", b.ID)))
	other := Op{ID: b.ID + 100, Disk: "t2", Kind: catalog.OpRename, Path: "x", Path2: "y", FileKey: "1"}
	var synced []string
	if _, err := p.ntfsDisk(func(call, name string) error {
		if call == "sync" {
			synced = append(synced, name)
		}
		return nil
	}).Recover(t.Context(), p.db, []Op{other, *a, *b}, repriseNow, retention); err != nil {
		t.Fatal(err)
	}
	if len(synced) == 0 || synced[0] != "tmp" {
		t.Errorf("the folders synced, in order: %q; want tmp/ first", synced)
	}
	p.resolvedSwap("past another disk's operation", a, b)
}

// A swap stopped once its third step moved b's copy out of tmp/ leaves nothing there under its renames, and the reprise
// makes nothing of tmp/ durable: that would make the copy's name there gone for good before its new one is durable
// (specs.md §17.1, §17.2). So too when the look at one of those names fails, which is said, and leaves that rename to
// its own reprise.
func TestTheRepriseOfASwapPastItsThirdStepLeavesTmp(t *testing.T) {
	for _, refused := range []bool{false, true} {
		p := swapPool(t, "d/a", "b")
		a, b, _, _ := p.beginSwap("d/a", "b")
		if err := os.MkdirAll(filepath.Join(p.mount, "Atoll", "tmp"), 0o700); err != nil {
			t.Fatal(err)
		}
		park := filepath.Join("Atoll", "tmp", fmt.Sprintf("%d.part", b.ID))
		p.move("media/b", park)
		p.move("media/d/a", "media/b")
		p.move(park, "media/d/a")
		var synced []string
		_, err := p.ntfsDisk(func(call, name string) error {
			switch {
			case refused && call == "stat" && name == fmt.Sprintf("%d.part", a.ID):
				return syscall.EACCES
			case call == "sync":
				synced = append(synced, name)
			}
			return nil
		}).Recover(t.Context(), p.db, []Op{*a, *b}, repriseNow, retention)
		if slices.Contains(synced, "tmp") || refused != (err != nil) || p.opState(b.ID) != "done" {
			t.Errorf("refused %v: %v, the folders synced %q, the second rename %s", refused, err, synced, p.opState(b.ID))
		}
		p.resolvedSwap(fmt.Sprintf("past its third step, refused %v", refused), a, b)
	}
}

// A part of a copy is no swap's: the reprise of the copy makes nothing of tmp/ durable before it syncs the way to its
// target, then the folder of its part, before it looks at either (specs.md §14.2, §17.2).
func TestTheRepriseOfACopyMakesNothingOfTmpDurableFirst(t *testing.T) {
	p := newPool(t, func(mount string) {
		put(t, mount, "media/Films/a", "film")
		put(t, mount, "media/Films/other", "x")
	})
	job := p.toCopy()
	op, err := catalog.BeginCreate(t.Context(), p.db, job, repriseNow)
	if err != nil {
		t.Fatal(err)
	}
	part, err := p.disk(nil).MakePart(op)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetCreateKey(t.Context(), p.db, op, keyOf(&part.Stat)); err != nil {
		t.Fatal(err)
	}
	_ = part.Close()
	var synced []string
	if _, err := p.disk(func(call, name string) error {
		if call == "sync" || call == "syncentry" {
			synced = append(synced, call+" "+name)
		}
		return nil
	}).Recover(t.Context(), p.db, []Op{*op}, repriseNow, retention); err != nil || p.opState(op.ID) != "undone" {
		t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
	}
	// The way to the copy's target, then the folder of its part, before either is looked at.
	if want := []string{"syncentry a", "sync Films", "sync media", "sync ", "sync tmp"}; len(synced) < len(want) || !slices.Equal(synced[:len(want)], want) {
		t.Errorf("synced, in order: %q; want %q first", synced, want)
	}
}

// What the reprise moves from tmp/ to a name of its rename is durable before the rename is resolved: the file at its new
// name, then that folder, given back the time it had, then tmp/ (specs.md §17.1, §17.2).
func TestTheRepriseOfASwapMakesWhatItPlacesDurable(t *testing.T) {
	p := swapPool(t, "d/a", "b")
	a, b, _, _ := p.beginSwap("d/a", "b")
	if err := os.MkdirAll(filepath.Join(p.mount, "Atoll", "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	p.move("media/b", filepath.Join("Atoll", "tmp", fmt.Sprintf("%d.part", b.ID)))
	p.move("media/d/a", "media/b")
	setMtimeAt(t, filepath.Join(p.mount, "media", "d"), time.Unix(1000, 0))
	var calls []string
	if _, err := p.ntfsDisk(func(call, name string) error {
		switch call {
		case "rename", "syncentry", "setmtime", "sync":
			calls = append(calls, call+" "+name)
		}
		return nil
	}).Recover(t.Context(), p.db, []Op{*b}, repriseNow, retention); err != nil || p.opState(b.ID) != "done" {
		t.Fatalf("%v, the rename %s", err, p.opState(b.ID))
	}
	moved := slices.Index(calls, "rename a")
	if want := []string{"rename a", "syncentry a", "setmtime d", "sync d", "sync tmp"}; moved < 0 || len(calls) < moved+len(want) ||
		!slices.Equal(calls[moved:moved+len(want)], want) {
		t.Errorf("the reprise made %q; want %q", calls, want)
	}
	if got := statAt(t, p.mount, "media/d").Mtime.Sec; got != 1000 {
		t.Errorf("the folder has the time %d", got)
	}
	p.resolvedSwap("placed", a, b)
}
