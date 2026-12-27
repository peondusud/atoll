package trash

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/value"
)

func hashOf(t *testing.T, b *bench, path string) []byte {
	t.Helper()
	f, err := catalog.FileAt(t.Context(), b.db, path)
	if err != nil || f == nil || len(f.Hash) == 0 {
		t.Fatalf("%s: %+v, %v, want a file with its hash", path, f, err)
	}
	return f.Hash
}

func TestAnEntryIsAskedWhateverComesBeforeIt(t *testing.T) {
	b := newBench(t)
	b.addFiles("b", "c")
	b.exec("UPDATE files SET state = 'conflict' WHERE lpath = CAST('c' AS BLOB)")
	a, z := hashOf(t, b, "a"), hashOf(t, b, "b")
	present := func(string) bool { return true }
	for _, tc := range []struct {
		name  string
		first catalog.TrashEntry
		files int
	}{
		{"a file in conflict", catalog.TrashEntry{Path: "c", Hash: a, Reason: "deleted"}, 1},
		{"no hash", catalog.TrashEntry{Path: "gone", Reason: "surplus"}, 0},
		{"its file holds it", catalog.TrashEntry{Path: "b", Hash: z, Reason: "deleted"}, 1},
		{"a deletion's", catalog.TrashEntry{Path: "gone", Hash: a, Reason: "deleted"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := tc.first
			first.OpID, first.Disk = 1, "t3"
			got, err := backings(t.Context(), b.db, present, []*catalog.TrashEntry{&first, {OpID: 2, Path: "old", Disk: "t3", Hash: a, Reason: "surplus"}})
			if err != nil {
				t.Fatal(err)
			}
			if got[1] == nil || len(got[1].files) != tc.files {
				t.Errorf("the first is backed by %+v, want %d files", got[1], tc.files)
			}
			if got[2] == nil || len(got[2].files) != 1 || !got[2].vouched {
				t.Errorf("the second is backed by %+v, want the file a, vouched for", got[2])
			}
		})
	}
}

func TestAnEntryThatGoesInAnothersPlaceIsAskedToo(t *testing.T) {
	b := newBench(t)
	b.addFiles("b")
	b.exec("UPDATE copies SET verified_ns = NULL WHERE file_id = (SELECT id FROM files WHERE lpath = CAST('b' AS BLOB))")
	a, z := hashOf(t, b, "a"), hashOf(t, b, "b")
	rows := map[int64]*catalog.TrashEntry{
		1: {OpID: 1, Path: "one", Disk: "t3", Hash: a, Reason: "surplus"},
		2: {OpID: 2, Path: "two", Disk: "t3", Hash: z, Reason: "surplus"},
		3: {OpID: 3, Path: "three", Disk: "t3", Hash: a, Reason: "surplus"},
	}
	for _, tc := range []struct {
		name string
		gone int64
		want []int64
	}{
		{"the second waits", 0, []int64{1, 3}},
		{"the first is gone", 1, []int64{3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			percent, err := value.ParsePercent("50%")
			if err != nil {
				t.Fatal(err)
			}
			in := &solver.PurgeInput{NowNS: 10, MaxSize: percent, Disks: []solver.TrashDisk{{ID: "t3", Capacity: 2, HasCapacity: true}}}
			for op := int64(1); op <= 3; op++ {
				in.Entries = append(in.Entries, solver.TrashEntry{Disk: "t3", OpID: op, Reason: "surplus", Size: 1, HasSize: true, DeletedNS: op, ExpiresNS: 100})
			}
			read := map[int64]int{}
			choice, asked, err := choosePurge(t.Context(), b.db, func(string) bool { return true }, in, func(op int64) (*catalog.TrashEntry, error) {
				read[op]++
				if op == tc.gone {
					return nil, nil //nolint:nilnil // an entry gone since the list was read
				}
				return rows[op], nil
			})
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, c := range choice.Purge {
				got = append(got, c.OpID)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("a purge reaches %v, want %v", got, tc.want)
			}
			for op := int64(1); op <= 3; op++ {
				if asked[op] == nil || read[op] != 1 {
					t.Errorf("entry %d: asked %+v, read %d times, want once", op, asked[op], read[op])
				}
			}
		})
	}
}

func TestASliceCountsWhatStays(t *testing.T) {
	b := newBench(t)
	b.goneAtJournal()
	b.prunedSurplus()
	b.overFull()
	items, summary, left := b.until(b.Now() + int64(time.Hour))
	if got := whyOf(items); !slices.Equal(got, []string{"max-size changed"}) || summary.Stayed != 1 || summary.Bytes != 0 || left {
		t.Errorf("%v, %+v, left %v, want one entry that stays", got, summary, left)
	}
}

func TestASliceGoesPastAnEntryGoneSinceItsChoice(t *testing.T) {
	b := trashed(t, "b", "c")
	b.overFull()
	second := b.text("SELECT op_id FROM trash ORDER BY op_id LIMIT 1 OFFSET 1")
	b.at["journaled"] = func() { b.exec("DELETE FROM trash WHERE op_id = " + second) }
	items, summary, left := b.until(b.Now() + int64(time.Hour))
	if got := whyOf(items); !slices.Equal(got, []string{"max-size purged", "max-size purged"}) || summary.Stayed != 0 || left {
		t.Errorf("%v, %+v, left %v, want the two others purged", got, summary, left)
	}
	if n := b.count("SELECT count(*) FROM trash"); n != 0 {
		t.Errorf("%d entries left", n)
	}
}

func TestADiskWhosePartStaysOpensAllTheSame(t *testing.T) {
	b := newBench(t)
	b.exec("INSERT INTO ops(id, disk_id, kind, path, path2, started_ns, state) VALUES (7, 't2', 'create', CAST('a' AS BLOB), CAST('7.part' AS BLOB), 1, 'undone')")
	tmp := filepath.Join(b.dirs["t2"], "Atoll", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(tmp, "7.part")
	if err := os.WriteFile(part, []byte("half a film"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out *bytes.Buffer
	for _, tc := range []struct {
		fail error
		says bool
	}{{syscall.EPERM, true}, {nil, false}} {
		out = logged(t)
		b.failOn("t2", "unlink", tc.fail)
		s := b.opened()
		h, err := s.Handle(t.Context(), "t2")
		s.Close()
		if h == nil || err != nil {
			t.Fatalf("t2: %v, %v", h, err)
		}
		_, there := os.Lstat(part)
		if said := strings.Contains(out.String(), "parts stay in tmp/"); said != tc.says || (there == nil) != tc.says {
			t.Errorf("unlink answers %v: said %v, the part %v, want %v", tc.fail, said, there, tc.says)
		}
	}
}
