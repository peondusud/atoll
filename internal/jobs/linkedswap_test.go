package jobs

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/layout"
	"github.com/peondusud/atoll/internal/names"
)

func (b *bench) linkedTo(id, from, to string) {
	b.t.Helper()
	media := filepath.Join(b.dirs[id], "media")
	if err := os.Link(filepath.Join(media, from), filepath.Join(media, to)); err != nil {
		b.t.Fatal(err)
	}
}

func linkedSwapPool(t *testing.T, fs names.Filesystem) *bench {
	t.Helper()
	b := newBenchWith(t, oneReplica, "t1", "t2")
	b.config.Disks[0].FS = fs
	b.write("t1", "a.mkv", "a film")
	b.linkedTo("t1", "a.mkv", "c.mkv")
	b.scan(true)
	b.passesLater(2)
	pastTick()
	b.gone[b.dirs["t2"]] = true
	for _, id := range []string{"t1", "t2"} {
		b.rename(id, "c.mkv", "b.mkv")
		b.rename(id, "a.mkv", "c.mkv")
	}
	b.passesLater(2)
	delete(b.gone, b.dirs["t2"])
	b.passesLater(1)
	b.now += 30_000_000_000
	return b
}

func (b *bench) linkedSwapSettled(inode uint64) {
	b.t.Helper()
	for _, id := range []string{"t1", "t2"} {
		for name, want := range map[string]string{"a.mkv": "absent", "b.mkv": "a film", "c.mkv": "a film"} {
			if got := b.readMedia(id, name); got != want {
				b.t.Errorf("%s holds %q at %s, want %q", id, got, name, want)
			}
		}
	}
	if at, beside := b.inodeOf("t1", "b.mkv"), b.inodeOf("t1", "c.mkv"); at != inode || beside != inode {
		b.t.Errorf("t1 holds the inodes %d and %d at the two names, want %d at each", at, beside, inode)
	}
	if n := b.count("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL OR gone_ns IS NOT NULL OR state <> 'ok'"); n != 0 {
		b.t.Errorf("%d copies are not at their file's name, in sync", n)
	}
	if n := b.count("SELECT count(*) FROM copies"); n != 4 {
		b.t.Errorf("%d copies, want 4", n)
	}
	if n := b.count("SELECT count(*) FROM trash"); n != 0 {
		b.t.Errorf("%d copies went to the trash", n)
	}
	if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
		b.t.Errorf("%d operations left planned", n)
	}
}

func TestTwoNamesOfOneInodeTradePlacesInTheCatalogAlone(t *testing.T) {
	want := []Operation{
		{Disk: "t1", Kind: KindRename, Path: "b.mkv", To: "c.mkv", Outcome: OutcomeAlready},
		{Disk: "t1", Kind: KindRename, Path: "c.mkv", To: "b.mkv", Outcome: OutcomeAlready},
	}
	for _, fs := range []names.Filesystem{names.Ext4, names.NTFS} {
		t.Run(string(fs), func(t *testing.T) {
			b := linkedSwapPool(t, fs)
			inode := b.inodeOf("t1", "b.mkv")
			for _, dry := range []bool{true, false} {
				var out *Outcome
				if dry {
					out = b.dryPass()
				} else {
					out = b.pass()
				}
				if fmt.Sprint(out.Operations) != fmt.Sprint(want) {
					t.Errorf("dry run %v: operations %+v, want %+v", dry, out.Operations, want)
				}
			}
			b.passesLater(3)
			b.linkedSwapSettled(inode)
			if n := b.count("SELECT count(*) FROM ops WHERE kind = 'rename'"); n != 0 {
				t.Errorf("%d renames journaled for names that lead to one inode", n)
			}
		})
	}
}

func TestARepriseOfALinkedSwapTakesNoNameAway(t *testing.T) {
	for _, tc := range []struct {
		name   string
		parked bool
		moved  bool
		first  bool
	}{
		{name: "both renames planned"},
		{name: "the first done", first: true},
		{name: "one name in tmp", parked: true},
		{name: "one name in tmp, the other moved", parked: true, moved: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := linkedSwapPool(t, names.Ext4)
			inode := b.inodeOf("t1", "b.mkv")
			key := fmt.Sprint(inode)
			planned, err := catalog.BeginHeldRenames(t.Context(), b.db, "t1", []catalog.Rename{
				{Path: "b.mkv", Target: "c.mkv", FileKey: key}, {Path: "c.mkv", Target: "b.mkv", FileKey: key},
			}, b.now, nil)
			if err != nil {
				t.Fatal(err)
			}
			media := filepath.Join(b.dirs["t1"], "media")
			if tc.parked {
				tmp := filepath.Join(b.dirs["t1"], "Atoll", "tmp")
				if err := os.MkdirAll(tmp, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(media, "c.mkv"), filepath.Join(tmp, layout.PartName(planned[1].ID))); err != nil {
					t.Fatal(err)
				}
			}
			if tc.moved {
				b.rename("t1", "b.mkv", "c.mkv")
			}
			if tc.first {
				if err := catalog.FinishRename(t.Context(), b.db, planned[0], &catalog.RenameDone{Nlink: 2}, nil); err != nil {
					t.Fatal(err)
				}
			}
			b.passesLater(5)
			b.linkedSwapSettled(inode)
		})
	}
}

func TestLinkedNamesWaitForTheViewAndEndRound(t *testing.T) {
	for _, names := range [][]string{{"a", "b"}, {"a", "b", "c"}} {
		for _, linked := range []int{2, len(names)} {
			t.Run(fmt.Sprint(len(names), " names, ", linked, " linked"), func(t *testing.T) {
				b := newBench(t, "t1", "t2")
				for i, name := range names {
					b.write("t1", name, "a film")
					if i > 0 && i < linked {
						b.linkedTo("t2", names[0], name)
					} else {
						b.write("t2", name, "a film")
					}
				}
				b.scan(true)
				pastTick()
				b.rename("t1", names[0], "x")
				for i := 1; i < len(names); i++ {
					b.rename("t1", names[i], names[i-1])
				}
				b.rename("t1", "x", names[len(names)-1])
				b.pass()
				b.now += settleNS + 60_000_000_000
				for _, name := range names {
					b.viewRow("create", "t2", name, "", "planned")
				}
				dryAsPass(t, b, "while the view holds it")
				if n := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND old_lpath IS NOT NULL"); n != len(names) {
					t.Fatalf("%d copies wait on t2, want %d", n, len(names))
				}
				b.exec("UPDATE view_ops SET state = 'undone'")
				b.pass()
				b.passesLater(3)
				if n := b.count("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL OR gone_ns IS NOT NULL OR state <> 'ok'"); n != 0 {
					t.Errorf("%d copies are not at their file's name, in sync", n)
				}
				for _, name := range names {
					if got := b.readMedia("t2", name); got != "a film" {
						t.Errorf("t2 holds %q at %s", got, name)
					}
				}
				if n := b.count("SELECT count(*) FROM trash"); n != 0 {
					t.Errorf("%d copies went to the trash", n)
				}
			})
		}
	}
}

func TestOneInodeIsOneKeyAndOneBirth(t *testing.T) {
	row := func(key string, born int64) *catalog.RenameRow {
		return &catalog.RenameRow{FileKey: sql.NullString{String: key, Valid: key != ""}, BtimeNS: sql.NullInt64{Int64: born, Valid: born != 0}}
	}
	for _, tc := range []struct {
		r, s *catalog.RenameRow
		want bool
	}{
		{row("7", 5), row("7", 5), true},
		{row("7", 0), row("7", 0), true},
		{row("7", 5), row("7", 6), false},
		{row("7", 5), row("7", 0), false},
		{row("7", 5), row("8", 5), false},
		{row("", 5), row("", 5), false},
	} {
		if got := isOneInode(tc.r, tc.s); got != tc.want {
			t.Errorf("%+v and %+v: %v, want %v", *tc.r, *tc.s, got, tc.want)
		}
	}
}

func TestRenamesThatFreeNothingEndTheirRound(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a", "a film")
	}
	b.scan(true)
	b.rename("t1", "a", "b")
	b.pass()
	b.now += settleNS + 60_000_000_000
	b.exec("CREATE TRIGGER back AFTER UPDATE OF old_lpath ON copies WHEN NEW.old_lpath IS NULL AND OLD.old_lpath IS NOT NULL BEGIN UPDATE copies SET old_lpath = OLD.old_lpath WHERE file_id = NEW.file_id AND disk_id = NEW.disk_id; END")
	ended := make(chan *Outcome, 1)
	go func() { ended <- b.pass() }()
	select {
	case out := <-ended:
		if len(out.Operations) != 1 || out.Operations[0].Outcome != "renamed" {
			t.Errorf("operations %+v, want the one rename", out.Operations)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the pass does not end")
	}
	b.exec("DROP TRIGGER back")
	b.passesLater(2)
	if n := b.count("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL"); n != 0 || b.readMedia("t2", "b") != "a film" {
		t.Errorf("%d copies behind, t2 holds %q at b", n, b.readMedia("t2", "b"))
	}
}
