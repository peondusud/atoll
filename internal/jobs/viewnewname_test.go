package jobs

import (
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

func renamedThroughView(t *testing.T, b *bench, from, to, failing string) {
	t.Helper()
	b.realClock()
	if failing != "" {
		b.fail[b.dirs[failing]] = func(call, _ string) error {
			if call == "rename" {
				return syscall.EIO
			}
			return nil
		}
		defer delete(b.fail, b.dirs[failing])
	}
	if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
}

func (b *bench) holdings(names ...string) string {
	var list []string
	for _, id := range b.ids() {
		for _, name := range names {
			if text := b.readMedia(id, name); text != "absent" {
				list = append(list, id+":"+name+"="+text)
			}
		}
	}
	return strings.Join(list, ", ")
}

func TestASaveAtItsFoldersNewNameTakesTheFileThere(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, passes := range []int{0, 1, 3} {
			for _, saves := range []string{"t2", "t2 t1", "t1 t2", "t2 t1 t2"} {
				if passes == 0 && strings.HasPrefix(saves, "t1") {
					continue
				}
				t.Run(fmt.Sprintf("%s, %d passes, saved on %s", direct, passes, saves), func(t *testing.T) {
					b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = %q\n", direct), "t1", "t2")
					besideTheRest(b)
					b.write("t1", "A/g", "a film")
					b.write("t2", "A/g", "a film")
					b.scan(true)
					b.passesLater(2)
					renamedThroughView(t, b, "A", "B", "t1")
					for range passes {
						b.passesLater(1)
					}
					last := ""
					for i, disk := range strings.Fields(saves) {
						last = fmt.Sprintf("saved %d", i+1)
						saveThroughView(t, b, disk, "B/g", last)
					}
					b.asTheDaemon(t)
					if got, want := b.holdings("A/g", "B/g"), "t1:B/g="+last+", t2:B/g="+last; got != want {
						t.Errorf("%s, want %s", got, want)
					}
					if n := len(b.openViewOps()); n > 0 || b.count("SELECT count(*) FROM files WHERE state = 'conflict'") > 0 {
						t.Errorf("%d operations of the view open: %s", n, b.filesLine())
					}
				})
			}
		}
	}
}

func TestAFileRenamedToTheNameASaveLeftStaysThere(t *testing.T) {
	for _, to := range []string{"B/h.save", "B/x"} {
		for _, saved := range []bool{true, false} {
			t.Run(fmt.Sprintf("to %s, saved %v", to, saved), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
				besideTheRest(b)
				for _, id := range b.ids() {
					b.write(id, "A/h", "film a")
				}
				b.write("t1", "B/h", "film b")
				b.write("t2", "B/h", "film b")
				b.scan(true)
				b.passesLater(2)
				if saved {
					saveThroughView(t, b, "t3", "B/h", "saved")
				}
				renamedThroughView(t, b, "A", "C", "")
				renamed := false
				b.fail[b.dirs["t3"]] = func(call, _ string) error {
					if !renamed && call == "stat" {
						renamed = true
						renamedThroughView(t, b, "C/h", to, "")
					}
					return nil
				}
				b.passesLater(1)
				delete(b.fail, b.dirs["t3"])
				b.gone = map[string]bool{b.dirs["t3"]: true}
				b.passesLater(3)
				b.gone = map[string]bool{}
				b.asTheDaemon(t)
				want := "t1:B/h=film b, t1:" + to + "=film a, t2:B/h=film b, t2:" + to + "=film a, t3:" + to + "=film a"
				if saved {
					want = "t1:" + to + "=film a, t2:" + to + "=film a, t3:B/h=saved, t3:" + to + "=film a"
				}
				if got := b.holdings("A/h", "C/h", "B/h", to); got != want || !renamed {
					t.Errorf("%s, want %s", got, want)
				}
				if n := len(b.openViewOps()); n > 0 {
					t.Errorf("%d operations of the view open: %s", n, b.filesLine())
				}
			})
		}
	}
}

func TestASaveAtTheNameAnotherFileCameToFacesIt(t *testing.T) {
	for _, c := range []struct {
		passes    int
		want      string
		conflicts int
	}{
		{0, "t1:B/h=saved, t2:B/g=film g, t2:B/h=saved, t3:B/g=film g", 0},
		{1, "t1:B/g=film h, t1:B/h=saved, t2:B/h=film g, t3:B/g=film h, t3:B/h=film g", 1},
		{3, "t1:B/g=film g, t1:B/h=saved, t2:B/g=film g, t2:B/h=saved, t3:B/g=film g", 0},
	} {
		t.Run(fmt.Sprintf("%d passes", c.passes), func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
			besideTheRest(b)
			for _, id := range b.ids() {
				b.write(id, "A/g", "film g")
			}
			b.write("t2", "B/h", "film h")
			b.write("t3", "B/h", "film h")
			b.scan(true)
			b.passesLater(2)
			renamedThroughView(t, b, "A/g", "B/g", "")
			b.rename("t2", "A/g", "B/h")
			pastTick()
			for range c.passes {
				b.passesLater(1)
			}
			renamedThroughView(t, b, "B/h", "B/g", "")
			saveThroughView(t, b, "t1", "B/h", "saved")
			b.asTheDaemon(t)
			if got := b.holdings("A/g", "B/g", "B/h"); got != c.want {
				t.Errorf("%s, want %s", got, c.want)
			}
			if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != c.conflicts {
				t.Errorf("%d conflicts, want %d: %s", n, c.conflicts, b.filesLine())
			}
			if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 't1' AND f.lpath = ?", []byte("B/h")); n != 1 {
				t.Errorf("the save has %d rows: %s", n, b.filesLine())
			}
		})
	}
}

func TestTheViewTakesAFileOnFromWhereItBroughtItAlone(t *testing.T) {
	op := func(id int64, kind, from, to, key string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Path: from, Path2: to, FileKey: key, State: catalog.OpDone, Disk: "t1"}
	}
	rename, replace := catalog.ViewRename, catalog.ViewReplace
	folder := func(id int64, from, to string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: rename, Path: from, Path2: to, State: catalog.OpDone, Disk: "t1", Folder: true}
	}
	for name, c := range map[string]struct {
		ops  []catalog.ViewOp
		lost int64
		want string
	}{
		"nothing":                             {nil, 0, "x"},
		"left since":                          {[]catalog.ViewOp{op(1, rename, "x", "y", "7")}, 0, "y"},
		"left by another before it came":      {[]catalog.ViewOp{op(1, rename, "x", "y", "9"), op(2, rename, "w", "x", "7")}, 0, "x"},
		"left by another, and it replaced":    {[]catalog.ViewOp{op(1, replace, "x", "y", "9"), op(2, replace, "w", "x", "7")}, 0, "x"},
		"another came":                        {[]catalog.ViewOp{op(1, rename, "x", "y", "9"), op(2, rename, "w", "x", "8")}, 0, "y"},
		"one no row holds came":               {[]catalog.ViewOp{op(1, rename, "x", "y", "9"), op(2, rename, "w", "x", "6")}, 0, "y"},
		"it came with no inode known":         {[]catalog.ViewOp{op(1, rename, "x", "y", "9"), op(2, rename, "w", "x", "")}, 0, "y"},
		"it came, then left":                  {[]catalog.ViewOp{op(1, rename, "x", "y", "9"), op(2, rename, "w", "x", "7"), op(3, rename, "x", "z", "7")}, 0, "z"},
		"it left and came back":               {[]catalog.ViewOp{op(1, rename, "x", "y", "7"), op(2, rename, "y", "x", "7")}, 0, "x"},
		"it came by a replacement since lost": {[]catalog.ViewOp{op(1, rename, "x", "y", "9"), op(2, replace, "w", "x", "7")}, 2, "y"},
		"it came twice":                       {[]catalog.ViewOp{op(1, rename, "w", "x", "7"), op(2, rename, "x", "y", "9"), op(3, rename, "w", "x", "7")}, 0, "x"},
		"it went elsewhere":                   {[]catalog.ViewOp{op(1, rename, "x", "y", "9"), op(2, rename, "w", "v", "7")}, 0, "y"},
		"a folder took its name":              {[]catalog.ViewOp{op(1, rename, "x", "y", "9"), folder(2, "w", "x")}, 0, "y"},
		"linked there":                        {[]catalog.ViewOp{op(1, rename, "x", "y", "9"), op(2, catalog.ViewLink, "w", "x", "7")}, 0, "y"},
	} {
		p := &pass{viewOps: c.ops, keyFiles: map[string]int64{"t1\x007": 1, "t1\x008": 2}, replacements: map[int64]replacement{c.lost: {lost: true}}}
		if got := p.viewPathOf(&catalog.FileRow{ID: 1, Path: "x"}); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestACopyAtItsFoldersNewNameTakesItsFileThereOnlyWhereNothingElseSaysOtherwise(t *testing.T) {
	folder := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Folder: true, Path: "A", Path2: "B", State: catalog.OpDone, Disk: "t2", AtNS: 5}
	another := catalog.ViewOp{ID: 2, Kind: catalog.ViewRename, Path: "B/g", Path2: "C/g", FileKey: "9", State: catalog.OpDone, Disk: "t2", AtNS: 6}
	for name, c := range map[string]struct {
		seen    solver.CopyVerdict
		sent    string
		keyFile int64
		taken   bool
		want    string
	}{
		"replaced there":                     {solver.VerdictReplaced, "B/g", 99, false, "B/g"},
		"as it was":                          {solver.VerdictThere, "B/g", 99, false, "B/g"},
		"another took the name of the other": {solver.VerdictReplaced, "", 99, true, "B/g"},
		"gone too":                           {solver.VerdictGone, "B/g", 99, false, ""},
		"the other sent from its old name":   {solver.VerdictReplaced, "A/g", 99, false, ""},
		"renamed on by the view, its own":    {solver.VerdictReplaced, "B/g", 0, false, ""},
		"the other sent from somewhere else": {solver.VerdictReplaced, "C/g", 99, false, ""},
	} {
		b := newBench(t, "t1", "t2")
		b.write("t1", "A/g", "a film")
		b.write("t2", "A/g", "a film")
		if c.taken {
			b.write("t2", "B/g", "another film")
		}
		b.scan(true)
		b.exec("UPDATE copies SET old_lpath = x'422f67' WHERE disk_id = 't1' AND file_id = (SELECT id FROM files WHERE lpath = x'412f67')")
		id := int64(b.count("SELECT id FROM files WHERE lpath = x'412f67'"))
		f, err := catalog.FileByID(t.Context(), b.db, id)
		if err != nil {
			t.Fatal(err)
		}
		p := newPass(b.db, b.config, b, false, nil, nil)
		p.direct = "restore"
		if p.session, err = trash.Open(t.Context(), b.db, b.config, b, false); err != nil {
			t.Fatal(err)
		}
		p.viewOps = []catalog.ViewOp{folder, another}
		p.keyFiles = map[string]int64{"t2\x009": c.keyFile}
		if c.keyFile == 0 {
			p.keyFiles["t2\x009"] = id
		}
		p.trashedAt = map[string]int64{"t2\x00" + c.sent: 7}
		p.walked = map[string]bool{"t1": true, "t2": true}
		p.seen = map[string][]watch.CopySeen{"t1": {{FileID: id, Verdict: c.seen}}, "t2": {{FileID: id, Verdict: solver.VerdictGone}}}
		if err := p.broughtBeside(t.Context(), f, map[string]int{"t1": 0, "t2": 1}); err != nil {
			t.Fatal(err)
		}
		if got := p.brought[broughtKey{id, "t1"}]; got != c.want || len(p.brought) > 1 {
			t.Errorf("%s: brought %v, want %q", name, p.brought, c.want)
		}
		p.session.Close()
	}
}
