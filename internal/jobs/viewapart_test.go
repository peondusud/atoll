package jobs

import "testing"

// An operation of the view that took a name on a disk failed, or out of the pool, before any pass, after another that
// emptied or made that name: what it left went with that disk, or is on the others, and the one before it is taken in as
// if it stood alone (specs.md §21.2; flaw 134 of conformance/models/README.md, the maintainer's remedy of 2026-12-19, "gone
// with its disk", as flaw 80's). The view presents what the disks left hold, none of it from that disk. Before, the
// operation before was compared with what the view presents from a disk no look reads, and neither was ever taken in: the
// view hid the file the other disks hold at that name, and refused a folder's rename above it, for good.
func TestAnOperationBeforeOneOnADiskNeverReadAgainIsTakenIn(t *testing.T) {
	rename := func(t *testing.T, b *bench, from, to string) {
		t.Helper()
		if err := b.gatedView().Rename(t.Context(), from, to, true, viewer); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(t *testing.T, b *bench, name string) {
		t.Helper()
		if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
			t.Fatal(err)
		}
	}
	// room leaves more room on one disk, where the view makes what it makes next.
	room := func(b *bench, disk string) {
		b.spaces = map[string][2]int64{}
		for _, id := range b.ids() {
			b.spaces[b.dirs[id]] = [2]int64{1 << 30, 1 << 28}
		}
		b.spaces[b.dirs[disk]] = [2]int64{1 << 30, 1 << 29}
	}
	create := func(t *testing.T, b *bench, disk, name string) {
		t.Helper()
		room(b, disk)
		f, _, err := b.gatedView().Create(t.Context(), name, 0o644, viewer)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteAt([]byte("made on "+disk), 0); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		if f.OnDisk() != disk {
			t.Fatalf("made on %s, want %s", f.OnDisk(), disk)
		}
		b.spaces = nil
	}
	const a, c = "the file a", "the file c, longer"
	for _, tc := range []struct {
		what string
		act  func(t *testing.T, b *bench)
		want map[string]string // what the view presents in the end, but for A/a and A/c as they were
	}{
		{
			what: "made and renamed, then made again there",
			act: func(t *testing.T, b *bench) {
				create(t, b, "t1", "A/x")
				rename(t, b, "A/x", "A/y")
				create(t, b, "t4", "A/x")
			},
			want: map[string]string{"A/a": a, "A/c": c, "A/y": "made on t1"},
		},
		{
			what: "renamed, then another file renamed there",
			act: func(t *testing.T, b *bench) {
				rename(t, b, "A/a", "A/b")
				rename(t, b, "A/c", "A/a")
			},
			want: map[string]string{"A/a": c, "A/b": a},
		},
		{
			what: "deleted, then another file renamed there",
			act: func(t *testing.T, b *bench) {
				remove(t, b, "A/a")
				rename(t, b, "A/c", "A/a")
			},
			want: map[string]string{"A/a": c},
		},
		{
			what: "deleted, then a new file renamed there",
			act: func(t *testing.T, b *bench) {
				create(t, b, "t4", "A/x")
				remove(t, b, "A/a")
				rename(t, b, "A/x", "A/a")
			},
			want: map[string]string{"A/c": c},
		},
		{
			what: "deleted, then made there",
			act: func(t *testing.T, b *bench) {
				remove(t, b, "A/a")
				create(t, b, "t4", "A/a")
			},
			want: map[string]string{"A/c": c},
		},
		{
			what: "renamed, then made there",
			act: func(t *testing.T, b *bench) {
				rename(t, b, "A/a", "A/b")
				create(t, b, "t4", "A/a")
			},
			want: map[string]string{"A/b": a, "A/c": c},
		},
		{
			what: "a folder removed, then made there",
			act: func(t *testing.T, b *bench) {
				if err := b.gatedView().Rmdir(t.Context(), "E", viewer); err != nil {
					t.Fatal(err)
				}
				room(b, "t4")
				if _, err := b.gatedView().Mkdir(t.Context(), "E", 0o755, viewer); err != nil {
					t.Fatal(err)
				}
				b.spaces = nil
			},
			want: map[string]string{"A/a": a, "A/c": c},
		},
	} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(tc.what+"/"+how, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3", "t4")
				b.write("t1", "A/a", a)
				b.write("t2", "A/a", a)
				b.write("t4", "A/c", c)
				pastTick()
				b.write("t2", "A/c", c)
				b.folder("t1", "E", 0o755)
				b.scan(true)
				pastTick()
				tc.act(t, b)
				if n := b.count("SELECT count(*) FROM view_ops WHERE disk_id = 't4'"); n == 0 {
					t.Fatal("the view did nothing on t4")
				}
				b.neverReadAgain(how, "t4")
				settlesThroughView(t, b)
				for _, name := range []string{"A/a", "A/b", "A/c", "A/x", "A/y"} {
					got := b.presented(name)
					switch want := tc.want[name]; {
					case got == "t4":
						t.Errorf("the view presents %s from t4, never read again", name)
					case got == "" && want != "":
						t.Errorf("the view presents nothing at %s, want %q", name, want)
					case got != "" && b.readMedia(got, name) != want:
						t.Errorf("the view presents %q at %s from %s, want %q", b.readMedia(got, name), name, got, want)
					}
				}
			})
		}
	}
}
