package jobs

import (
	"fmt"
	"testing"

	"github.com/peondusud/atoll/internal/config"
)

// neverReadAgain takes a disk out of what the passes read, as atoll disk fail or a configuration without it does.
func (b *bench) neverReadAgain(how, id string) {
	b.t.Helper()
	switch how {
	case "failed":
		for i := range b.config.Disks {
			if b.config.Disks[i].ID == id {
				b.config.Disks[i].State = config.DiskFailed
			}
		}
	case "retired":
		b.withoutDisk(id)
	default:
		b.t.Fatalf("no way %q to take a disk out", how)
	}
}

// A file saved through the view by a temporary file renamed onto its name, whose disk then fails, or leaves the pool,
// before any pass: the version saved went with that disk and replaced nothing (specs.md §21.2; flaw 132 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-19, "the version before stays"). The last version the
// disks still hold at the name stays, the view presents it, Atoll copies it up to the file's level, and the view's
// operations are taken in. Before, the pass carried the save out on the other disks as a deletion, every copy to the
// trash, or left it open for good. What the user did after the save stands: a deletion, a rename.
func TestASaveThroughTheViewLostWithItsDiskLeavesTheVersionBefore(t *testing.T) {
	const name, before, saved = "A/g.mkv", "film A/g", "the version saved"
	for _, how := range []string{"failed", "retired"} {
		for _, direct := range []string{"propagate", "restore"} {
			for _, c := range []struct {
				what     string
				held     []string // the disks that hold the file
				replicas int
				act      func(t *testing.T, b *bench)
				at, want string // the name and the version the pool holds in the end, none when want is empty
			}{
				{
					what: "over its copy there", held: []string{"t1", "t2", "t4"}, replicas: 1, at: name, want: before,
					act: func(t *testing.T, b *bench) { saveThroughView(t, b, "t4", name, saved) },
				},
				{
					what: "over a version saved on another disk", held: []string{"t1", "t2", "t4"}, replicas: 1, at: name, want: "a first version",
					act: func(t *testing.T, b *bench) {
						saveThroughView(t, b, "t1", name, "a first version")
						saveThroughView(t, b, "t4", name, saved)
					},
				},
				{
					what: "twice there", held: []string{"t1", "t2", "t4"}, replicas: 1, at: name, want: before,
					act: func(t *testing.T, b *bench) {
						saveThroughView(t, b, "t4", name, "a first version")
						saveThroughView(t, b, "t4", name, saved)
					},
				},
				{
					what: "on a disk that held no copy", held: []string{"t1", "t2"}, replicas: 1, at: name, want: before,
					act: func(t *testing.T, b *bench) { saveThroughView(t, b, "t4", name, saved) },
				},
				{
					what: "on a disk that held no copy, the last one sent to the trash", held: []string{"t1"}, at: name,
					act: func(t *testing.T, b *bench) { saveThroughView(t, b, "t4", name, saved) },
				},
				{
					what: "then deleted", held: []string{"t1", "t2"}, replicas: 1, at: name,
					act: func(t *testing.T, b *bench) {
						saveThroughView(t, b, "t4", name, saved)
						if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
							t.Fatal(err)
						}
					},
				},
				{
					what: "then renamed", held: []string{"t1", "t2", "t4"}, replicas: 1, at: "A/z.mkv", want: before,
					act: func(t *testing.T, b *bench) {
						saveThroughView(t, b, "t4", name, saved)
						if err := b.gatedView().Rename(t.Context(), name, "A/z.mkv", true, viewer); err != nil {
							t.Fatal(err)
						}
					},
				},
				{
					// The name the other disks hold it by, the rename of the copy in the trash gone with it (observation 31).
					what: "over a file renamed there just before", held: []string{"t1", "t2"}, replicas: 1, at: name, want: before,
					act: func(t *testing.T, b *bench) {
						if err := b.gatedView().Rename(t.Context(), name, "A/n.mkv", true, viewer); err != nil {
							t.Fatal(err)
						}
						saveThroughView(t, b, "t4", "A/n.mkv", saved)
					},
				},
				{
					what: "a file of the pool renamed there", held: []string{"t1", "t2"}, replicas: 1, at: name, want: before,
					act: func(t *testing.T, b *bench) {
						if err := b.gatedView().Rename(t.Context(), "B/h.mkv", name, false, viewer); err != nil {
							t.Fatal(err)
						}
					},
				},
			} {
				t.Run(how+"/"+direct+"/"+c.what, func(t *testing.T) {
					b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", c.replicas, direct), "t1", "t2", "t3", "t4")
					for _, id := range c.held {
						b.write(id, name, before)
					}
					if c.what == "a file of the pool renamed there" {
						b.write("t4", "B/h.mkv", "the long film B/h")
					}
					b.scan(true)
					pastTick()
					c.act(t, b)
					b.neverReadAgain(how, "t4")
					settlesThroughView(t, b)
					holds := 0
					for _, id := range []string{"t1", "t2", "t3"} {
						switch got := b.readMedia(id, c.at); got {
						case "absent":
						case c.want:
							holds++
						default:
							t.Errorf("%s holds %q at %s, want %q", id, got, c.at, c.want)
						}
					}
					if want := c.replicas + 1; c.want != "" && holds < want {
						t.Errorf("%d disks left hold %s, want %d", holds, c.at, want)
					}
					got := b.presented(c.at)
					if (got == "" || got == "t4") != (c.want == "") {
						t.Errorf("the view presents %s from %q, want %q", c.at, got, c.want)
					}
					if c.want == "" && b.count("SELECT count(*) FROM trash") == 0 {
						t.Error("no version in the trash, which a restore would bring back")
					}
				})
			}
		}
	}
}

// The same, over a file of the pool that another disk holds a copy of: it took the name, and the pass carries that out on
// the other disks, the file that was there to the trash (specs.md §21.2).
func TestAFileRenamedOntoAnotherThroughTheViewOnADiskFailedSinceIsCarriedOut(t *testing.T) {
	const name = "A/g.mkv"
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
			b.write("t1", name, "film A/g")
			b.write("t2", name, "film A/g")
			b.write("t2", "B/h.mkv", "the long film B/h")
			b.write("t3", "B/h.mkv", "the long film B/h")
			b.scan(true)
			pastTick()
			if err := b.viewWithout("t3").Rename(t.Context(), "B/h.mkv", name, false, viewer); err != nil {
				t.Fatal(err)
			}
			b.neverReadAgain(how, "t2")
			settlesThroughView(t, b, "B/h.mkv")
			for _, id := range []string{"t1", "t3"} {
				if got := b.readMedia(id, name); got != "the long film B/h" {
					t.Errorf("%s holds %q at %s, want the file renamed there", id, got, name)
				}
			}
			if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't1' AND reason = 'deleted'"); n != 1 {
				t.Errorf("%d copies of the file that was there in t1's trash, want 1", n)
			}
		})
	}
}

// A file deleted through the view, then made again there, then saved over by a version that went with its disk: that save
// replaced nothing, but the deletion before it stands, and the version deleted comes back from no disk.
func TestAFileDeletedBeforeAVersionLostWithItsDiskStaysDeleted(t *testing.T) {
	const name, again = "A/g.mkv", "made again since"
	for _, how := range []string{"failed", "retired"} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(how+"/"+direct, func(t *testing.T) {
				b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = %q\n", direct), "t1", "t2", "t3")
				b.write("t1", name, "film A/g")
				b.write("t3", name, "film A/g")
				b.scan(true)
				pastTick()
				if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
					t.Fatal(err)
				}
				b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 41, 1 << 40}, b.dirs["t2"]: {1 << 41, 1 << 39}, b.dirs["t3"]: {1 << 41, 1 << 39}}
				f, _, err := b.gatedView().Create(t.Context(), name, 0o644, viewer)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteAt([]byte(again), 0); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				if b.readMedia("t1", name) != again {
					t.Fatal("the view did not make the file again on t1")
				}
				saveThroughView(t, b, "t2", name, "the version saved")
				pastTick()
				b.neverReadAgain(how, "t2")
				settlesThroughView(t, b)
				for _, id := range []string{"t1", "t3"} {
					if got := b.readMedia(id, name); got != "absent" && got != again {
						t.Errorf("%s holds %q, deleted through the view", id, got)
					}
				}
			})
		}
	}
}

// A copy edited directly beside one a replacement lost with its disk had sent to the trash of that disk: the replacement
// replaced nothing, and the first pass that may decide the edit takes it as a modification, with no wait.
func TestAnEditBesideAReplacementLostWithItsDiskIsDecidedAtOnce(t *testing.T) {
	const name = "A/g.mkv"
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t4")
			for _, id := range []string{"t1", "t2", "t4"} {
				b.write(id, name, "film A/g")
			}
			b.write("t4", "B/h.mkv", "the long film B/h")
			b.scan(true)
			pastTick()
			if err := b.gatedView().Rename(t.Context(), "B/h.mkv", name, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.write("t2", name, "edited since")
			b.neverReadAgain(how, "t4")
			b.realClock()
			b.now += settleNS + 60_000_000_000
			if out := b.pass(); len(out.Decisions) != 1 || out.Decisions[0].Path != name || out.Decisions[0].Kind != "modified" {
				t.Errorf("the first pass decides %+v, want the edit alone", out.Decisions)
			}
			if got := b.readMedia("t1", name); got != "edited since" {
				t.Errorf("t1 holds %q", got)
			}
		})
	}
}

// A copy changed directly after the view deleted the file, or saved over it, on a disk that then fails or leaves the pool:
// the change stays, as it does with that disk there (specs.md §15.4, §15.12; flaw 131 of conformance/models/README.md,
// the maintainer's remedy of 2026-12-19, "the change stays"). It is copied to the other disks, and the view's operations
// are taken in. Before, the pass decided the change first, the disk never read again counting for nothing, then read the
// deletion from the view's journal and sent every copy to the trash, the one just changed among them.
func TestAChangeAfterADeletionThroughTheViewStaysOnceItsDiskIsNeverReadAgain(t *testing.T) {
	const name, written = "A/g.mkv", "written into since"
	for _, how := range []string{"", "failed", "retired"} {
		for _, direct := range []string{"propagate", "restore"} {
			for _, c := range []struct {
				what string
				out  string
				act  func(t *testing.T, b *bench)
			}{
				{what: "deleted, then written", out: "t1", act: func(t *testing.T, b *bench) {
					if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
						t.Fatal(err)
					}
					b.write("t2", name, written)
				}},
				{what: "written, then deleted", out: "t1", act: func(t *testing.T, b *bench) {
					b.write("t2", name, written)
					pastTick()
					if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
						t.Fatal(err)
					}
				}},
				{what: "saved, then written", out: "t2", act: func(t *testing.T, b *bench) {
					if how == "" {
						t.Skip("with every disk there, two versions, a conflict")
					}
					saveThroughView(t, b, "t2", name, "the version saved")
					b.write("t1", name, written)
				}},
				{what: "saved twice, then written", out: "t2", act: func(t *testing.T, b *bench) {
					if how == "" {
						t.Skip("with every disk there, two versions, a conflict")
					}
					saveThroughView(t, b, "t1", name, "a first version")
					saveThroughView(t, b, "t2", name, "the version saved")
					b.write("t1", name, written)
				}},
			} {
				t.Run(how+"/"+direct+"/"+c.what, func(t *testing.T) {
					b := actsBench(t, direct)
					c.act(t, b)
					pastTick()
					if how != "" {
						b.neverReadAgain(how, c.out)
					}
					settlesThroughView(t, b)
					for _, id := range []string{"t1", "t2", "t3"} {
						if how != "" && id == c.out {
							continue
						}
						if got := b.readMedia(id, name); got != written {
							t.Errorf("%s holds %q, want what was written into the copy left", id, got)
						}
					}
					if got := b.presented(name); got == "" || b.readMedia(got, name) != written {
						t.Errorf("the view presents %s from %q, want what was written", name, got)
					}
				})
			}
		}
	}
}
