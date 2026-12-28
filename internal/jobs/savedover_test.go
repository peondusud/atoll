package jobs

import (
	"fmt"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

// A film on t1 and t3 is saved through the view, and the save lands on t2, over something there that is no copy in sync
// of it: its own stale copy, a file put there directly, or another film's copy behind. Before any pass walks t2, the
// view then deletes the film, renames it, puts another file in its place, or saves a new one once it is deleted. What
// the view did last is what every disk holds in the end, as with a pass in between, t3 there all along or away at first
// (specs.md §15.12, §21.2; "Saved over something else, then deleted" in conformance/models/README.md; in v0.1.1 too).
// Before, no row said that the film had that version on t2, and it came back in its version before, from t1 and t3,
// where its user had deleted it, renamed it or replaced it.
func TestWhatTheViewDidToAFileItSavedOverSomethingElseStands(t *testing.T) {
	const name, renamed, first = "Films/x.mkv", "Films/y.mkv", "Films/w.mkv"
	type form struct{ on, act, away, direct string }
	var forms []form
	for _, on := range []string{"stale", "unrecorded", "behind"} {
		for _, act := range []string{"deleted", "saved again, deleted", "renamed", "renamed, deleted", "replaced by another", "deleted, made again"} {
			forms = append(forms, form{on, act, "", "restore"})
		}
		forms = append(forms, form{on, "deleted", "", "propagate"}, form{on, "deleted", "t3", "restore"}, form{on, "renamed", "t3", "restore"})
	}
	// Renamed through the view first, then saved at its new name over a file put there directly.
	for _, on := range []string{"nothing", "stale", "behind"} {
		forms = append(forms, form{on, "renamed first, saved, deleted", "t3", "restore"}, form{on, "renamed first, saved", "t3", "restore"})
	}
	for _, tc := range forms {
		t.Run(tc.on+", "+tc.act+", "+tc.away+", "+tc.direct, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+tc.direct+"\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Shows/keep.mkv", "kept")
				b.write(id, "Films/keep.mkv", "kept too")
			}
			b.write("t2", "Films/there.mkv", "another")
			pastTick()
			b.write("t3", "Films/there.mkv", "another")
			switch tc.on {
			case "behind", "stale":
				b.write("t1", name, "film x")
				b.write("t2", name, "film x")
				b.scan(true)
				b.passesLater(2)
				b.gone[b.dirs["t2"]] = true
				if tc.on == "behind" {
					b.rename("t1", name, "Shows/x.mkv")
					b.passesLater(3)
				}
				saveThroughView(t, b, "t1", name, "film z")
				b.passesLater(3)
			default:
				b.write("t1", name, "film z")
				b.write("t3", name, "film z")
				b.scan(true)
				b.passesLater(2)
			}
			b.gone = map[string]bool{}
			if tc.away != "" {
				b.gone[b.dirs[tc.away]] = true
			}
			want := map[string]string{name: "absent", renamed: "absent", first: "absent"}
			do := func(err error) {
				if err != nil {
					t.Error(err)
				}
			}
			acts := func() {
				if tc.on == "unrecorded" {
					b.write("t2", name, "put directly")
				}
				at := name
				if strings.HasPrefix(tc.act, "renamed first") {
					at = first
					do(b.gatedView().Rename(t.Context(), name, at, false, viewer))
					b.write("t2", at, "put directly")
				}
				saveThroughView(t, b, "t2", at, "film z, again")
				switch tc.act {
				case "saved again, deleted":
					saveThroughView(t, b, "t2", at, "film z, thrice")
				case "renamed", "renamed, deleted":
					do(b.gatedView().Rename(t.Context(), at, renamed, false, viewer))
					at = renamed
				case "replaced by another":
					do(b.gatedView().Rename(t.Context(), "Films/there.mkv", at, false, viewer))
					want[at] = "another"
					return
				}
				if !strings.Contains(tc.act, "deleted") {
					want[at] = "film z, again"
					return
				}
				do(b.gatedView().Unlink(t.Context(), at, viewer))
				if tc.act == "deleted, made again" {
					saveThroughView(t, b, "t2", at, "film w")
					want[at] = "film w"
				}
			}
			b.realClock()
			if tc.on == "behind" || tc.on == "stale" {
				// As the first pass that finds t2 back looks at it, before a job of that disk runs.
				done := false
				b.fail[b.dirs["t2"]] = func(call, n string) error {
					if !done && call == "info" && n == "media" {
						done = true
						acts()
					}
					return nil
				}
			} else {
				acts()
			}
			b.passesLater(3)
			b.gone = map[string]bool{}
			b.passesLater(5)
			for n, content := range want {
				held := 0
				for _, id := range b.ids() {
					switch got := b.readMedia(id, n); got {
					case content:
						held++
					case "absent":
					default:
						t.Errorf("%s holds %q at %s, want %q: %s", id, got, n, content, b.filesLine())
					}
				}
				if content != "absent" && held < 2 {
					t.Errorf("%d disks hold %q at %s, want 2: %s", held, content, n, b.filesLine())
				}
			}
			if left := b.openViewOps(); len(left) > 0 {
				t.Errorf("operations of the view never taken in: %+v", left)
			}
			if n := b.count("SELECT COUNT(*) FROM files WHERE state = 'conflict'"); n > 0 {
				t.Errorf("%d files in conflict: %s", n, b.filesLine())
			}
		})
	}
}

// Of the saves the view made on a disk over something else than a copy in sync, the walk gives a row to those alone the
// view then moved or sent to the trash by an operation done, at the names the walk looks at.
func TestASaveOverSomethingElseIsRecordedOnlyOnceTheViewMovedIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "x", "a film")
	b.write("t1", "z", "another")
	b.write("t2", "z", "another")
	b.scan(true)
	b.exec("UPDATE files SET updated_ns = 1")
	id := func(path string) int64 {
		return int64(b.count("SELECT id FROM files WHERE lpath = ?", []byte(path)))
	}
	other := b.text("SELECT c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 't2' AND f.lpath = ?", []byte("z"))
	save := catalog.ViewOp{ID: 5, Kind: catalog.ViewReplace, Path: "x.save", Path2: "x", State: catalog.OpDone, Disk: "t2", FileKey: "70", OpID: 1,
		OpKind: catalog.OpTrash, OpDisk: "t2", OpFileKey: "7", AtNS: 100}
	save.Presented.Int64, save.Presented.Valid = id("x"), true
	with := func(v catalog.ViewOp, change func(*catalog.ViewOp)) catalog.ViewOp {
		change(&v)
		return v
	}
	unlink := catalog.ViewOp{ID: 6, Kind: catalog.ViewUnlink, Path: "x", State: catalog.OpDone, Disk: "t2", FileKey: "70", OpID: 2, OpKind: catalog.OpTrash, OpDisk: "t2", AtNS: 200}
	rename := catalog.ViewOp{ID: 6, Kind: catalog.ViewRename, Path: "x", Path2: "y", State: catalog.OpDone, Disk: "t2", FileKey: "70", AtNS: 200}
	again := with(save, func(v *catalog.ViewOp) { v.ID, v.FileKey, v.OpFileKey, v.AtNS = 6, "71", "70", 200 })
	for name, c := range map[string]struct {
		ops   []catalog.ViewOp
		names []watch.Named
		want  bool
	}{
		"deleted":                    {[]catalog.ViewOp{save, unlink}, nil, true},
		"renamed":                    {[]catalog.ViewOp{save, rename}, nil, true},
		"replaced by another file":   {[]catalog.ViewOp{save, with(again, func(v *catalog.ViewOp) { v.FileKey = other })}, nil, true},
		"renamed onto another file":  {[]catalog.ViewOp{save, with(again, func(v *catalog.ViewOp) { v.Path, v.Path2, v.FileKey, v.OpFileKey = "x", "z", "70", other })}, nil, true},
		"written into":               {[]catalog.ViewOp{save, with(rename, func(v *catalog.ViewOp) { v.Kind, v.Path2 = catalog.ViewWrite, "" })}, nil, false},
		"saved again":                {[]catalog.ViewOp{save, again}, nil, false},
		"still there":                {[]catalog.ViewOp{save}, nil, false},
		"another file deleted":       {[]catalog.ViewOp{save, with(unlink, func(v *catalog.ViewOp) { v.FileKey = "8" })}, nil, false},
		"another file renamed":       {[]catalog.ViewOp{save, with(rename, func(v *catalog.ViewOp) { v.FileKey = "8" })}, nil, false},
		"another disk's trash":       {[]catalog.ViewOp{save, with(unlink, func(v *catalog.ViewOp) { v.Disk, v.OpDisk = "t1", "t1" })}, nil, false},
		"that inode of another disk": {[]catalog.ViewOp{save, with(rename, func(v *catalog.ViewOp) { v.Disk = "t1" })}, nil, false},
		"a folder renamed":           {[]catalog.ViewOp{save, with(rename, func(v *catalog.ViewOp) { v.Folder = true })}, nil, false},
		"its deletion under way":     {[]catalog.ViewOp{save, with(unlink, func(v *catalog.ViewOp) { v.State = catalog.OpPlanned })}, nil, false},
		"the save under way":         {[]catalog.ViewOp{with(save, func(v *catalog.ViewOp) { v.State = catalog.OpPlanned }), unlink}, nil, false},
		"nothing sent to the trash":  {[]catalog.ViewOp{with(save, func(v *catalog.ViewOp) { v.OpID = 0 }), unlink}, nil, false},
		"trashed on another disk":    {[]catalog.ViewOp{with(save, func(v *catalog.ViewOp) { v.OpDisk = "t1" }), unlink}, nil, false},
		"a save of another file":     {[]catalog.ViewOp{with(save, func(v *catalog.ViewOp) { v.Presented.Int64 = id("z") }), unlink}, nil, false},
		"at a name no file has":      {[]catalog.ViewOp{with(save, func(v *catalog.ViewOp) { v.Path2 = "w" }), unlink}, nil, false},
		"looked at by its name":      {[]catalog.ViewOp{save, unlink}, []watch.Named{{Path: "a"}, {Path: "x"}}, true},
		"not looked at":              {[]catalog.ViewOp{save, unlink}, []watch.Named{{Path: "xy"}, {Path: "x/a"}}, false},
	} {
		p := newPass(b.db, b.config, b, true, nil, nil)
		p.viewOps = c.ops
		var err error
		if p.keyFiles, err = keyFilesOf(t.Context(), b.db, c.ops, nil); err != nil {
			t.Fatal(err)
		}
		got, err := p.savedSince(t.Context(), "t2", c.names)
		if err != nil {
			t.Fatal(err)
		}
		if (len(got) == 1 && got[0] == catalog.SavedCopy{FileID: id("x"), AtNS: 100}) != c.want || len(got) > 1 {
			t.Errorf("%s: %+v, want one %v", name, got, c.want)
		}
		if on1, err := p.savedSince(t.Context(), "t1", c.names); err != nil || len(on1) > 0 {
			t.Errorf("%s: %+v on the other disk, %v", name, on1, err)
		}
	}
	if !looksAt([]watch.Named{{Path: "a"}}, "a/b") {
		t.Error("a look at a folder does not look below it")
	}
}

// A version the pass sent to the trash for a replacement of the view holds the operations at its name while the catalog
// still holds that very copy, found gone, on a disk still read; one that waits already waits on.
func TestAVersionAPassSentToTheTrashHoldsItsNameUntilItsFileIsDecided(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "x", "a film")
	b.write("t2", "x", "a film")
	b.scan(true)
	key := b.text("SELECT file_key FROM copies WHERE disk_id = 't2'")
	b.neverReadAgain("failed", "t1")
	for name, c := range map[string]struct {
		gone    bool
		version viewVersion
		want    bool
	}{
		"gone, not decided":    {true, viewVersion{disk: "t2", key: key}, true},
		"there again":          {false, viewVersion{disk: "t2", key: key}, false},
		"decided":              {true, viewVersion{disk: "t2", key: "1"}, false},
		"with no inode":        {true, viewVersion{disk: "t2"}, false},
		"on a disk taken out":  {true, viewVersion{disk: "t1", key: b.text("SELECT file_key FROM copies WHERE disk_id = 't1'")}, false},
		"still on its disk":    {true, viewVersion{disk: "t2", key: "1", waits: true}, true},
		"still there, no word": {false, viewVersion{disk: "t2", waits: true}, true},
	} {
		b.exec("UPDATE copies SET gone_ns = NULL, gone_kind = NULL")
		if c.gone {
			b.exec("UPDATE copies SET gone_ns = 9, gone_kind = 'gone'")
		}
		p := newPass(b.db, b.config, b, true, nil, nil)
		p.replaced = []*viewVersion{&c.version}
		if err := p.replacedUndecided(t.Context()); err != nil {
			t.Fatal(err)
		}
		if c.version.waits != c.want {
			t.Errorf("%s: waits %v, want %v", name, c.version.waits, c.want)
		}
	}
}

// A dry run gives a version saved over something else no row: it writes nothing.
func TestADryRunRecordsNoSaveOverSomethingElse(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "x", "a film")
	b.scan(true)
	b.write("t2", "x", "put directly")
	saveThroughView(t, b, "t2", "x", "a film, again")
	if err := b.gatedView().Unlink(t.Context(), "x", viewer); err != nil {
		t.Fatal(err)
	}
	b.dryPass()
	if n := b.count("SELECT COUNT(*) FROM copies WHERE disk_id = 't2'"); n != 0 {
		t.Errorf("a dry run wrote %d rows of t2", n)
	}
	b.passesLater(3)
	if got := b.filesLine(); got != "" {
		t.Errorf("the film deleted is still there: %s", got)
	}
}
