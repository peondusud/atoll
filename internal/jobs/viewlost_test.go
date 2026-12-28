package jobs

import (
	"fmt"
	"syscall"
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
			b.lookedOnItsClock()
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

// Through the view, all on t1 before a pass: F renamed onto B, which goes to the trash; A, on t1 alone, renamed onto F's
// new name; a new file saved at A's old name, on t2; then that name renamed back to F's old one. t1 then fails, or
// leaves the pool. A's version went with t1, and its replacement of F replaced nothing: F, the version before, stays,
// and the rename back, made after it, stands, F back at its old name (flaw 132, "the version before stays"). The passes
// carry it all out on the other disks, in the order of the journal (flaw 160, "in order"): B goes, F stays where t3
// holds it, the save is a file of its own, and every operation of the view is taken in. Before, F's renames there and
// back were never carried out, as the replacement lost with t1 read as the end of their chain; they stayed open, with
// the save that waited for them, until the net let go of them a day later (the random test of the passes, seed
// 127806; in v0.1.1 too).
func TestALostSavesRenameBackIsCarriedOutInOrder(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		for _, passFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, a pass with it away first %v", how, passFirst), func(t *testing.T) {
				const fg, sag, sbg = "Films/g.mkv", "Shows/A/g.mkv", "Shows/B/g.mkv"
				const rules = "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"propagate\"\n"
				b := newBenchWith(t, rules, "t1", "t2", "t3")
				for _, id := range []string{"t1", "t2", "t3"} {
					for i := range 8 {
						b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
					}
					b.write(id, sbg, "film B")
				}
				b.write("t1", fg, "film F")
				b.write("t3", fg, "film F")
				b.write("t1", sag, "film A")
				b.scan(true)
				b.passesLater(2)
				w := b.gatedView()
				for _, r := range [][2]string{{fg, sbg}, {sag, sbg}} {
					pastTick()
					b.realClock()
					if err := w.Rename(t.Context(), r[0], r[1], false, viewer); err != nil {
						t.Fatal(err)
					}
				}
				pastTick()
				b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 41, 1 << 39}, b.dirs["t2"]: {1 << 41, 1 << 40}, b.dirs["t3"]: {1 << 41, 1 << 39}}
				b.realClock()
				f, _, err := w.Create(t.Context(), sag+".save", 0o644, viewer)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteAt([]byte("saved A"), 0); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				pastTick()
				b.realClock()
				if err := w.Rename(t.Context(), sag+".save", sag, false, viewer); err != nil {
					t.Fatal(err)
				}
				if got := b.readMedia("t2", sag); got != "saved A" {
					t.Fatalf("the save landed elsewhere than t2: t2 holds %q", got)
				}
				pastTick()
				b.realClock()
				if err := w.Rename(t.Context(), sbg, fg, false, viewer); err != nil {
					t.Fatal(err)
				}
				if passFirst {
					b.gone = map[string]bool{b.dirs["t1"]: true}
					b.passesLater(1)
					b.gone = map[string]bool{}
				}
				// Out of the configuration, the disk leaves its rules there, as atoll disk remove does.
				b.base += rules
				b.neverReadAgain(how, "t1")
				restsAsTheDaemon(t, b, "t1")
				if open := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); open > 0 {
					t.Errorf("%d operations of the view are not taken in: %s", open, b.filesLine())
				}
				for id, want := range map[string]string{"t2": "absent", "t3": "film F"} {
					if got := b.readMedia(id, fg); got != want {
						t.Errorf("%s holds %q at F's name, not %q: %s", id, got, want, b.filesLine())
					}
				}
				for _, id := range []string{"t2", "t3"} {
					if got := b.readMedia(id, sbg); got != "absent" {
						t.Errorf("%s holds %q at B's name: %s", id, got, b.filesLine())
					}
				}
				if got := b.readMedia("t2", sag); got != "saved A" {
					t.Errorf("t2 holds %q at A's old name, not the save", got)
				}
				if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('" + sag + "' AS BLOB) AND c.disk_id = 't2'"); n != 1 {
					t.Errorf("the save has %d rows on t2: %s", n, b.filesLine())
				}
				if b.count("SELECT count(*) FROM files WHERE state = 'conflict'") > 0 {
					t.Errorf("a conflict: %s", b.filesLine())
				}
			})
		}
	}
}

// A file renamed through the view onto another, the rename failing on a disk or not, a pass between, then removed
// through the view at its new name, one of its disks unplugged or not, with deletes.direct = "restore": what the view
// sent to the trash is the very inode the earlier rename brought there, which the catalog may still hold at the name it
// had before. That removal waits for the rename to be taken in, and the file stays removed (specs.md §21.2). Before, it
// was taken in with no word left of that file, which came back from its copy on the disk away, though the user had
// renamed it then removed it through the view (the random test of the passes, seed 122476, reduced).
func TestAFileTheViewRenamedThenRemovedStaysRemoved(t *testing.T) {
	for _, form := range []string{"fail-away", "fail-here", "away", "here"} {
		t.Run(form, func(t *testing.T) {
			const sag, sah, sbh = "Shows/A/g.mkv", "Shows/A/h.mkv", "Shows/B/h.mkv"
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, sag, "film "+sag)
				b.write(id, sah, "film "+sah)
			}
			b.write("t1", sbh, "film "+sbh)
			b.write("t2", sbh, "film "+sbh)
			b.scan(true)
			for range 2 {
				b.realClock()
				b.now += settleNS + 60_000_000_000
				b.pass()
			}
			pastTick()
			if form == "fail-away" || form == "fail-here" {
				b.fail[b.dirs["t3"]] = func(call, _ string) error {
					if call == "rename" {
						return syscall.EIO
					}
					return nil
				}
			}
			b.realClock()
			err := b.gatedView().Rename(t.Context(), sbh, sah, false, viewer)
			delete(b.fail, b.dirs["t3"])
			if err != nil && form != "fail-away" && form != "fail-here" {
				t.Fatal(err)
			}
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
			pastTick()
			away := form == "fail-away" || form == "away"
			b.realClock()
			if away {
				err = b.viewWithout("t2").Unlink(t.Context(), sah, viewer)
			} else {
				err = b.gatedView().Unlink(t.Context(), sah, viewer)
			}
			if err != nil {
				t.Fatal(err)
			}
			pastTick()
			if away {
				b.gone = map[string]bool{b.dirs["t2"]: true}
			}
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
			b.gone = map[string]bool{}
			if err := b.gatedView().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			restsAsTheDaemon(t, b)
			for _, id := range []string{"t1", "t2", "t3"} {
				if a, h := b.readMedia(id, sah), b.readMedia(id, sbh); a != "absent" || h != "absent" {
					t.Errorf("%s holds A/h=%q B/h=%q, which the view's user removed: %s", id, a, h, b.filesLine())
				}
			}
		})
	}
}

// A file renamed through the view onto another, then saved there through the view, the save landing on a third disk,
// before a pass took them in; one of the disks unplugged at the next pass, then failed: the deletions it held go with
// it, and the name the file deleted held is free for the save, which the next pass, at once, takes in and replicates
// (specs.md §15.4; flaw 82 of conformance/models/README.md, "gone with its disk, deletions too"). Before, the pass that
// let those deletions go asked for no next pass, its walks having come first: the save waited in one copy, the view's
// operations open, until the next whole pass (the random test of the passes, seed 140088, reduced).
func TestADeletionGoneWithItsDiskFreesItsNameAtOnce(t *testing.T) {
	const fh, sbh, saved = "Films/h.mkv", "Shows/B/h.mkv", "saved Shows/B/h.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
		}
	}
	b.write("t1", fh, "film "+fh)
	b.write("t1", sbh, "film "+sbh)
	b.write("t2", sbh, "film "+sbh)
	b.scan(true)
	b.passesLater(2)
	pastTick()
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), fh, sbh, false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	saveThroughView(t, b, "t3", sbh, saved)
	b.passesLater(1)
	b.gone = map[string]bool{b.dirs["t2"]: true}
	b.passesLater(1)
	b.neverReadAgain("failed", "t2")
	b.gone = map[string]bool{}
	b.realClock()
	b.now += settleNS + 60_000_000_000
	b.asTheDaemon(t)
	for _, id := range []string{"t1", "t3"} {
		if got := b.readMedia(id, sbh); got != saved {
			t.Errorf("%s holds %q at %s, not the save: %s", id, got, sbh, b.filesLine())
		}
		if got := b.readMedia(id, fh); got != "absent" {
			t.Errorf("%s holds %q at %s, which the view's user renamed", id, got, fh)
		}
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
		t.Errorf("%d operations of the view not taken in", n)
	}
}

// A file renamed through the view to a temporary name, which a pass saw or not, then onto another, on one disk; a new file saved
// or not at its old name, on another disk. That disk then fails, or leaves the pool. The replacement went with it and
// replaced nothing (flaw 132): the file keeps the temporary name, with the copy lost, the other keeps its version where it
// has one, and the save is a file of its own, every operation of the view taken in. Before, the pass still gave the file
// the name it had replaced, which the other held: it waited for it for good, path-taken at each pass, the view presenting
// the other from the disk lost, which no read reached (the random test of the passes, seed 202158).
func TestAReplacementLostWithItsDiskGivesNoName(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		for _, saved := range []bool{false, true} {
			for form := range 4 {
				elsewhere, between := form&1 != 0, form&2 == 0
				t.Run(fmt.Sprintf("%s, a save at the old name %v, the other elsewhere too %v, a pass between %v", how, saved, elsewhere, between), func(t *testing.T) {
					const rules = "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n"
					b := newBenchWith(t, rules, "t1", "t2", "t3")
					for _, id := range b.ids() {
						for i := range 8 {
							b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
						}
					}
					b.write("t3", "F/g.mkv", "film F")
					b.write("t3", "S/g.mkv", "film S")
					want := map[string]string{"t1 F/g.mkv": "absent", "t2 F/g.mkv": "absent", "t1 S/g.mkv": "absent", "t2 S/g.mkv": "absent"}
					if elsewhere {
						b.write("t1", "F/g.mkv", "film F")
						want["t1 F/g.mkv"] = "film F"
					}
					b.scan(true)
					b.passesLater(2)
					for _, r := range [][2]string{{"S/g.mkv", "F/g.mkv.save"}, {"F/g.mkv.save", "F/g.mkv"}} {
						pastTick()
						b.realClock()
						if err := b.gatedView().Rename(t.Context(), r[0], r[1], false, viewer); err != nil {
							t.Fatal(err)
						}
						pastTick()
						if between && r[0] == "S/g.mkv" {
							b.pass()
						}
					}
					if saved {
						saveWithout(t, b, "", "t2", "S/g.mkv", "saved")
						want["t2 S/g.mkv"] = "saved"
						pastTick()
					}
					// Out of the configuration, the disk leaves its rules there, as atoll disk remove does.
					b.base += rules
					b.neverReadAgain(how, "t3")
					restsAsTheDaemon(t, b, "t3")
					for at, version := range want {
						if got := b.readMedia(at[:2], at[3:]); got != version {
							t.Errorf("%s: %q, want %q: %s", at, got, version, b.filesLine())
						}
					}
					if open := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); open > 0 {
						t.Errorf("%d operations of the view are not taken in: %s", open, b.filesLine())
					}
				})
			}
		}
	}
}
